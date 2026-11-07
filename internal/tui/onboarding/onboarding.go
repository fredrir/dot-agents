// Package onboarding implements the model configuration wizard shown on first run and from
// settings. It owns only the dialog: the app saves the config and opens a session when it
// receives the save event.
package onboarding

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const keyCommandTimeout = 30 * time.Second

// maskedKey is a fixed-width stand-in for a literal API key. It deliberately
// does not scale with the secret: the number of dots must not leak the length.
const maskedKey = "••••••••"

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Options configures a wizard. File and Key prefill an existing setup; Probe lets the app (or a
// test) verify a provider without network access. Probe receives the provider snapshot and the
// resolved API key, matching models.Probe minus the optional model id.
//
// Key is the app's already resolved key for the prefilled provider. When the API key field still
// matches the prefilled value, validation uses Key directly instead of resolving a $ENV or
// !command spec again. If Key is empty the wizard resolves the spec itself.
type Options struct {
	Path  string
	File  config.File
	Key   string
	Probe func(context.Context, config.Provider, string) ([]string, error)
}

type page int

const (
	pageIntro page = iota
	pageProvider
	pageBaseURL
	pageAPI
	pageKey
	pageModels
	pageValidate
	pageReview
)

type validation int

const (
	validationIdle validation = iota
	validationRunning
	validationDone
	validationFailed
)

var apiChoices = []struct {
	Value string
	Label string
}{
	{config.APIResponses, "OpenAI responses"},
	{config.APICompletions, "OpenAI chat completions"},
}

// Model is a centered overlay.Modal wizard.
type Model struct {
	opts Options
	path string

	page page
	api  int

	provider field
	baseURL  field
	apiKey   field
	models   field

	keyInitial string
	keyPreset  string
	revealKey  bool

	err string

	validation validation
	probeIDs   []string
	probeErr   error
	// saveWithoutValidation is the explicit escape hatch on the review page.
	saveWithoutValidation bool

	seq    int
	cancel context.CancelFunc

	cursorX, cursorY int
	cursorHidden     bool
}

type field struct {
	runes  []rune
	cursor int
}

type probeMsg struct {
	seq  int
	ids  []string
	fail error
}

// New builds a wizard prefilled from Options.File. Path defaults to config.DefaultPath when the
// caller does not provide one.
func New(opts Options) *Model {
	if strings.TrimSpace(opts.Path) == "" {
		if path, err := config.DefaultPath(); err == nil {
			opts.Path = path
		}
	}
	m := &Model{opts: opts, path: opts.Path}
	m.prefill()
	return m
}

func (m *Model) prefill() {
	file := m.opts.File
	name := ""
	if ref := strings.TrimSpace(file.Model); strings.Contains(ref, "/") {
		name, _, _ = strings.Cut(ref, "/")
	}
	if _, ok := file.Providers[name]; !ok {
		names := make([]string, 0, len(file.Providers))
		for provider := range file.Providers {
			names = append(names, provider)
		}
		slices.Sort(names)
		name = ""
		if len(names) > 0 {
			name = names[0]
		}
	}
	provider := file.Providers[name]
	m.provider.set(name)
	m.baseURL.set(provider.BaseURL)
	m.api = 0
	for i, choice := range apiChoices {
		if choice.Value == provider.API {
			m.api = i
		}
	}
	key := provider.APIKey
	if key == "" {
		key = m.opts.Key
	}
	m.apiKey.set(key)
	m.keyInitial, m.keyPreset = key, m.opts.Key
	ids := make([]string, 0, len(provider.Models))
	for _, model := range provider.Models {
		ids = append(ids, model.ID)
	}
	m.models.set(strings.Join(ids, ", "))
}

func (m *Model) Kind() overlay.Kind { return overlay.Center }

func (m *Model) Title() string { return "Model setup" }

// Path is the config file the wizard describes; the save event carries the contents for it.
func (m *Model) Path() string { return m.path }

// Close cancels an in-flight probe. The app may call it when dismissing the modal without an esc.
func (m *Model) Close() {
	m.seq++
	m.cancelProbe()
}

// Handle implements overlay.Modal. All typing goes through the focused single-line field.
func (m *Model) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.key(msg)
	case tea.PasteMsg:
		if m.field() == nil {
			return overlay.Event{}, nil, true
		}
		text := singleLine(msg.Content)
		if m.page == pageModels {
			text = strings.ReplaceAll(normalizeNewlines(msg.Content), "\n", ", ")
			text = singleLine(text)
		}
		if text == "" {
			return overlay.Event{}, nil, true
		}
		m.field().insert(text)
		if m.field() == &m.apiKey {
			m.keyPreset = ""
		}
		m.invalidate()
		m.err = ""
		return overlay.Event{}, nil, true
	case probeMsg:
		if msg.seq != m.seq {
			return overlay.Event{}, nil, true
		}
		if msg.fail != nil {
			m.validation = validationFailed
			m.probeErr = msg.fail
			m.probeIDs = nil
			return overlay.Event{}, nil, true
		}
		ids := append([]string(nil), msg.ids...)
		slices.Sort(ids)
		m.validation = validationDone
		m.probeIDs = slices.Compact(ids)
		m.probeErr = nil
		return overlay.Event{}, nil, true
	default:
		return overlay.Event{}, nil, false
	}
}

func (m *Model) key(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	switch msg.String() {
	case "ctrl+c":
		m.cancelProbe()
		return overlay.Close(), nil, true
	case "esc":
		return m.back()
	case "ctrl+s":
		return m.save()
	case "ctrl+r":
		if m.page == pageKey {
			m.revealKey = !m.revealKey
			m.err = ""
			return overlay.Event{}, nil, true
		}
	case "shift+tab":
		return m.back()
	case "tab":
		return m.next()
	case "enter":
		if m.page == pageReview {
			return m.save()
		}
		return m.next()
	}
	switch m.page {
	case pageAPI:
		switch msg.String() {
		case "up", "k", "left", "h":
			m.api = max(m.api-1, 0)
			m.invalidate()
			return overlay.Event{}, nil, true
		case "down", "j", "right", "l":
			m.api = min(m.api+1, len(apiChoices)-1)
			m.invalidate()
			return overlay.Event{}, nil, true
		}
	case pageValidate:
		if msg.String() == "r" {
			return overlay.Event{}, m.startProbe(), true
		}
	case pageReview:
		switch msg.String() {
		case "r":
			// Retry validation from review; the retry hint is shown when it failed.
			if m.validation != validationRunning {
				return overlay.Event{}, m.startProbe(), true
			}
			return overlay.Event{}, nil, true
		case "x", " ", "space":
			m.saveWithoutValidation = !m.saveWithoutValidation
			m.err = ""
			return overlay.Event{}, nil, true
		}
	default:
		// Intro and text-field pages have no page-specific keys.
	}
	if f := m.field(); f != nil {
		m.edit(f, msg)
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, true
}

func (m *Model) edit(f *field, msg tea.KeyPressMsg) {
	before := f.text()
	switch msg.String() {
	case "left":
		f.move(-1)
	case "right":
		f.move(1)
	case "home", "ctrl+a":
		f.cursor = 0
	case "end", "ctrl+e":
		f.cursor = len(f.runes)
	case "backspace":
		f.backspace()
	case "delete":
		f.deleteForward()
	case "ctrl+u":
		f.clear()
	case "ctrl+w":
		f.deleteWord()
	default:
		text := msg.Text
		if text == "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && unicode.IsPrint(msg.Code) {
			text = string(msg.Code)
		}
		if text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return
		}
		f.insert(text)
	}
	if f.text() == before {
		return // moving the caret or pressing backspace at the start changes nothing
	}
	if f == &m.apiKey {
		// The app's pre-resolved key no longer describes the field.
		m.keyPreset = ""
	}
	m.invalidate()
	m.err = ""
}

func (m *Model) next() (overlay.Event, tea.Cmd, bool) {
	if m.page == pageIntro {
		m.page = pageProvider
		m.err = ""
		return overlay.Event{}, nil, true
	}
	if err := m.validatePage(m.page); err != nil {
		m.err = err.Error()
		return overlay.Event{}, nil, true
	}
	m.err = ""
	if m.page == pageModels {
		m.page = pageValidate
		return overlay.Event{}, m.startProbe(), true
	}
	m.page = min(m.page+1, pageReview)
	return overlay.Event{}, nil, true
}

func (m *Model) back() (overlay.Event, tea.Cmd, bool) {
	m.err = ""
	if m.page == pageIntro {
		m.cancelProbe()
		return overlay.Close(), nil, true
	}
	if m.page == pageValidate {
		m.seq++
		m.cancelProbe()
		m.validation = validationIdle
		m.probeIDs, m.probeErr = nil, nil
	}
	m.page--
	if m.page == pageValidate && m.validation == validationIdle {
		return overlay.Event{}, m.startProbe(), true
	}
	return overlay.Event{}, nil, true
}

// save jumps to the review page from anywhere, then emits the config only when validation has
// passed or the user explicitly enabled "save without validating".
func (m *Model) save() (overlay.Event, tea.Cmd, bool) {
	if m.page != pageReview {
		if problem, err := m.firstProblem(); err != nil {
			m.page, m.err = problem, err.Error()
			return overlay.Event{}, nil, true
		}
		m.page = pageReview
	}
	if m.validation != validationDone && !m.saveWithoutValidation {
		switch m.validation {
		case validationRunning:
			m.err = "validation is still running; wait for it or enable \"save without validating\""
		case validationFailed:
			m.err = "validation failed; retry it or enable \"save without validating\""
		default:
			m.err = "this setup has not been validated; validate it or enable \"save without validating\""
		}
		return overlay.Event{}, nil, true
	}
	file := m.file()
	if err := file.Validate(); err != nil {
		m.err = err.Error()
		return overlay.Event{}, nil, true
	}
	m.seq++
	m.cancelProbe()
	return overlay.Event{Kind: "save", Data: file}, nil, true
}

func (m *Model) firstProblem() (page, error) {
	for _, candidate := range []page{pageProvider, pageBaseURL, pageAPI, pageKey, pageModels} {
		if err := m.validatePage(candidate); err != nil {
			return candidate, err
		}
	}
	return pageReview, nil
}

func (m *Model) validatePage(p page) error {
	switch p {
	case pageProvider:
		name := strings.TrimSpace(m.provider.text())
		switch {
		case name == "":
			return errors.New("provider name is required")
		case strings.Contains(name, "/"):
			return errors.New("provider name cannot contain /")
		}
	case pageBaseURL:
		raw := strings.TrimSpace(m.baseURL.text())
		if raw == "" {
			return errors.New("base URL is required")
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return errors.New("base URL must be an absolute http:// or https:// URL")
		}
	case pageAPI:
		if m.api < 0 || m.api >= len(apiChoices) {
			return errors.New("choose an API type")
		}
	case pageKey:
		spec := strings.TrimSpace(m.apiKey.text())
		if strings.HasPrefix(spec, "$") {
			name := strings.Trim(strings.TrimPrefix(spec, "$"), "{}")
			if name == "" {
				return errors.New("API key: environment variable name is empty")
			}
		}
		if strings.HasPrefix(spec, "!") && strings.TrimSpace(spec[1:]) == "" {
			return errors.New("API key: command is empty")
		}
	case pageModels:
		if len(m.modelIDs()) == 0 {
			return errors.New("enter at least one model id")
		}
	default:
		// Intro, validation and review have no editable fields to validate.
	}
	return nil
}

func (m *Model) startProbe() tea.Cmd {
	m.cancelProbe()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.seq++
	seq := m.seq
	m.validation = validationRunning
	m.probeIDs, m.probeErr = nil, nil
	m.err = ""
	provider := m.providerConfig()
	spec := strings.TrimSpace(m.apiKey.text())
	preset, usePreset := m.keyPreset, m.keyPreset != "" && spec == m.keyInitial
	probe := m.opts.Probe
	if probe == nil {
		probe = func(ctx context.Context, provider config.Provider, key string) ([]string, error) {
			return models.Probe(ctx, provider, key, "")
		}
	}
	return func() tea.Msg {
		key := preset
		if !usePreset {
			var err error
			if key, err = resolveKey(ctx, spec); err != nil {
				return probeMsg{seq: seq, fail: err}
			}
		}
		ids, err := probe(ctx, provider, key)
		return probeMsg{seq: seq, ids: ids, fail: err}
	}
}

func (m *Model) cancelProbe() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

// invalidate drops a validation that no longer describes the fields on screen.
func (m *Model) invalidate() {
	if m.validation != validationIdle {
		m.seq++
		m.cancelProbe()
	}
	m.validation = validationIdle
	m.probeIDs, m.probeErr = nil, nil
	m.saveWithoutValidation = false
}

func (m *Model) field() *field {
	switch m.page {
	case pageProvider:
		return &m.provider
	case pageBaseURL:
		return &m.baseURL
	case pageKey:
		return &m.apiKey
	case pageModels:
		return &m.models
	default:
		return nil
	}
}

func (m *Model) providerName() string { return strings.TrimSpace(m.provider.text()) }

func (m *Model) baseURLText() string { return strings.TrimSpace(m.baseURL.text()) }

func (m *Model) apiKeySpec() string { return strings.TrimSpace(m.apiKey.text()) }

func (m *Model) modelIDs() []string {
	var ids []string
	for _, part := range strings.Split(m.models.text(), ",") {
		id := strings.TrimSpace(part)
		if id == "" || slices.Contains(ids, id) {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func (m *Model) providerConfig() config.Provider {
	name := m.providerName()
	existing := m.opts.File.Providers[name]
	return config.Provider{
		API: m.apiValue(), BaseURL: m.baseURLText(), APIKey: m.apiKeySpec(),
		Headers: existing.Headers, Compat: existing.Compat,
	}
}

func (m *Model) apiValue() string {
	if m.api < 0 || m.api >= len(apiChoices) {
		return config.APIResponses
	}
	return apiChoices[m.api].Value
}

func (m *Model) file() config.File {
	name := m.providerName()
	providers := make(map[string]config.Provider, len(m.opts.File.Providers)+1)
	for key, value := range m.opts.File.Providers {
		providers[key] = value
	}
	existing := providers[name]
	provider := m.providerConfig()
	provider.Headers, provider.Compat = existing.Headers, existing.Compat
	ids := m.modelIDs()
	for _, id := range ids {
		model := config.Model{ID: id}
		for _, old := range existing.Models {
			if old.ID == id {
				model = old
				break
			}
		}
		provider.Models = append(provider.Models, model)
	}
	providers[name] = provider
	ref := ""
	if len(ids) > 0 {
		ref = name + "/" + ids[0]
	}
	return config.File{
		Model: ref, Thinking: m.opts.File.Thinking,
		Providers: providers, Subagents: m.opts.File.Subagents,
	}
}

func (m *Model) Render(env overlay.Env) []string {
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	width := max(env.Width, 1)
	m.cursorX, m.cursorY = 0, 0
	m.cursorHidden = false
	var body, tail []string
	toggleLine, errorStart := -1, -1
	add := func(line string) { body = append(body, line) }
	addTail := func(line string) { tail = append(tail, line) }
	addWrapped := func(style lipgloss.Style, text string) {
		for _, line := range wrap(text, width) {
			add(style.Render(line))
		}
	}
	addTailWrapped := func(style lipgloss.Style, text string) {
		for _, line := range wrap(text, width) {
			addTail(style.Render(line))
		}
	}
	addField := func(label, hint string, f *field, shown string) {
		prefix := t.Muted.Render(label + ": ")
		avail := width - lipgloss.Width(prefix)
		if avail < 4 {
			add(prefix)
			prefix = "  "
			avail = width - lipgloss.Width(prefix)
		}
		if len(f.runes) == 0 && hint != "" {
			add(prefix + t.Faint.Render(clip(hint, max(avail, 1))))
			m.cursorX, m.cursorY = lipgloss.Width(prefix), len(body)-1
			return
		}
		window, caret := fieldWindow(shown, f.cursor, max(avail, 1))
		add(prefix + t.Text.Render(window))
		m.cursorX, m.cursorY = lipgloss.Width(prefix)+caret, len(body)-1
	}
	reviewRow := func(label, value string) {
		prefix := label + ": "
		if width <= lipgloss.Width(prefix)+4 {
			add(t.Muted.Render(prefix))
			addWrapped(t.Text, value)
			return
		}
		add(t.Muted.Render(prefix) + t.Text.Render(clip(value, width-lipgloss.Width(prefix))))
	}

	if m.page != pageIntro {
		add(t.Faint.Render(fmt.Sprintf("Step %d of %d", int(m.page), int(pageReview))))
	}
	add(t.Accent.Bold(true).Render(m.pageTitle()))
	add("")

	switch m.page {
	case pageIntro:
		if m.configured() {
			addWrapped(t.Text, "This setup is already configured. The wizard can change the provider, endpoint, key and models; the existing thinking level is kept.")
		} else {
			addWrapped(t.Text, "No model configured. dot-agents needs an OpenAI-compatible provider before it can answer.")
		}
		add("")
		addWrapped(t.Muted, "Saving writes the provider, base URL, API key and model list to:")
		addWrapped(t.Accent, m.path)
		add("")
		addWrapped(t.Faint, "The first model id becomes the default model. The wizard validates the connection before saving unless you explicitly skip validation.")
	case pageProvider:
		addWrapped(t.Muted, "A short name for this provider. It prefixes model references and cannot contain a slash.")
		add("")
		addField("Provider", "example: openai, ntnu, local", &m.provider, m.provider.text())
		add("")
		addWrapped(t.Faint, "Model refs look like "+m.orPlaceholder(m.providerName(), "provider")+"/"+m.orPlaceholder(first(m.modelIDs()), "model")+".")
	case pageBaseURL:
		addWrapped(t.Muted, "The OpenAI-compatible API root. Use the URL exactly as the provider documents it; a trailing /v1 is kept and /models is appended for validation.")
		add("")
		addField("Base URL", "https://api.openai.com/v1", &m.baseURL, m.baseURL.text())
	case pageAPI:
		addWrapped(t.Muted, "Choose how requests are sent. Responses is the newer OpenAI API; chat completions works with most compatible servers. Both use the same model list endpoint.")
		add("")
		for i, choice := range apiChoices {
			marker := "  "
			style := t.Text
			if i == m.api {
				marker, style = "› ", t.Accent
			}
			add(style.Render(marker+choice.Label) + t.Faint.Render("  "+choice.Value))
		}
		add("")
		addWrapped(t.Faint, "up/down changes the selection.")
	case pageKey:
		addWrapped(t.Muted, "The API key is stored in the config. It can be a literal value, a $ENV_VAR reference or a !command. Leave it empty for a local server without auth.")
		add("")
		addField("API key", "empty (no key)", &m.apiKey, m.shownKey(m.apiKeySpec()))
		add("")
		addWrapped(t.Faint, m.keyKind())
	case pageModels:
		addWrapped(t.Muted, "One or more model ids, comma separated. The first id becomes the default; every id is saved under this provider.")
		add("")
		addField("Models", "gpt-4o, gpt-4o-mini", &m.models, m.models.text())
		if ids := m.modelIDs(); len(ids) > 1 {
			add("")
			addWrapped(t.Faint, "Default: "+ids[0])
		}
	case pageValidate:
		addWrapped(t.Muted, "Validation asks the provider for its model list so the endpoint and key are checked before saving.")
		add("")
		switch m.validation {
		case validationRunning:
			glyph := spinnerFrames[env.Frame%len(spinnerFrames)]
			if env.Accessible {
				glyph = "…"
			}
			addTail(t.Accent.Render(glyph + " contacting " + m.orPlaceholder(m.baseURLText(), "the endpoint")))
		case validationDone:
			addTail(t.Success.Render("✓ connected") + t.Faint.Render(fmt.Sprintf(", %d model%s listed", len(m.probeIDs), plural(len(m.probeIDs)))))
			if len(m.probeIDs) > 0 {
				addTail("")
				addTail(t.Muted.Render("available:"))
				shown := m.probeIDs
				more := ""
				if len(shown) > 12 {
					more = fmt.Sprintf(", … and %d more", len(shown)-12)
					shown = shown[:12]
				}
				addTailWrapped(t.Text, strings.Join(shown, ", ")+more)
			}
			if missing := m.missingModels(); len(missing) > 0 {
				addTail("")
				addTail(t.Warning.Render("not listed: ") + t.Warning.Render(strings.Join(missing, ", ")))
				addTailWrapped(t.Faint, "Some providers omit models from the list. Saving is allowed; test a prompt after saving.")
			}
		case validationFailed:
			addTail(t.Error.Render("✗ could not validate"))
			if m.probeErr != nil {
				addTail("")
				addTailWrapped(t.Error, m.probeErr.Error())
			}
			addTail("")
			addTailWrapped(t.Muted, "Press r to retry. You can continue and save without validating from the review page.")
		default:
			addTail(t.Faint.Render("Not validated yet."))
			addTailWrapped(t.Faint, "Press r to contact the provider.")
		}
		addTail("")
		addTailWrapped(t.Faint, "esc goes back; enter continues to review.")
	case pageReview:
		addWrapped(t.Muted, "Saving writes these settings to:")
		addWrapped(t.Accent, m.path)
		add("")
		reviewRow("Provider", m.orPlaceholder(m.providerName(), "(missing)"))
		reviewRow("Base URL", m.orPlaceholder(m.baseURLText(), "(missing)"))
		reviewRow("API", m.apiValue())
		reviewRow("API key", m.keyDescription())
		reviewRow("Models", m.orPlaceholder(strings.Join(m.modelIDs(), ", "), "(missing)"))
		reviewRow("Default", m.defaultRef())
		addTail("")
		switch m.validation {
		case validationRunning:
			addTail(t.Warning.Render("Validation: running…"))
		case validationDone:
			addTail(t.Success.Render("Validation: passed") + t.Faint.Render(fmt.Sprintf(", %d models listed", len(m.probeIDs))))
		case validationFailed:
			addTail(t.Error.Render("Validation: failed"))
			if m.probeErr != nil {
				addTailWrapped(t.Error, m.probeErr.Error())
			}
		default:
			addTail(t.Warning.Render("Validation: not run"))
		}
		addTail("")
		toggle := "[ ]"
		if m.saveWithoutValidation {
			toggle = "[x]"
		}
		addTail(t.Warning.Render(toggle+" save without validating") + t.Faint.Render("  (x toggles)"))
		toggleLine = len(tail) - 1
		if m.saveWithoutValidation {
			addTailWrapped(t.Warning, "Saving without validation may write a key or endpoint that does not work.")
		}
	}
	if m.err != "" {
		addTail("")
		errorStart = len(tail)
		addTailWrapped(t.Error, "✗ "+m.err)
	}

	// Status, the validation error and the skip-validation toggle are the
	// reason the user pressed save; reserve them before optional review lines.
	// If the reserved block alone is taller than the box, fitReservedTail keeps
	// the toggle, the error and a cue rather than the leading status prose.
	visibleBody := len(body)
	trimmed := false
	if env.Height > 0 && len(body)+len(tail) > env.Height {
		height := env.Height
		switch {
		case len(tail) >= height:
			hidden := len(body) + len(tail) - max(height-1, 0)
			cue := t.Faint.Render(fmt.Sprintf("… %d more", hidden))
			tail = fitReservedTail(tail, height, toggleLine, errorStart, cue)
			body, visibleBody, trimmed = nil, 0, true
		default:
			budget := height - len(tail)
			if len(body) > budget {
				trimmed = true
				visibleBody = max(budget-1, 0)
				if budget > 0 {
					more := len(body) - visibleBody
					body = append(body[:visibleBody], t.Faint.Render(fmt.Sprintf("… %d more", more)))
				} else {
					body = nil
				}
			}
		}
	}
	lines := slices.Concat(body, tail)
	if trimmed && m.cursorY >= visibleBody {
		m.cursorHidden = true
	}

	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, clip(line, width))
	}
	if m.cursorY >= len(out) {
		m.cursorY = max(len(out)-1, 0)
	}
	return out
}

// fitReservedTail keeps the review toggle and the leading error line visible
// when the reserved block alone is taller than the box. A cue is included from
// three rows up; only a two-row box sacrifices the cue instead of the toggle.
func fitReservedTail(tail []string, height, toggleLine, errorStart int, cue string) []string {
	if height <= 0 || len(tail) == 0 {
		return nil
	}
	if height == 1 {
		return tail[len(tail)-1:]
	}
	withCue := height >= 3
	limit := height
	if withCue {
		limit--
	}
	keep := make([]int, 0, limit)
	switch {
	case toggleLine >= 0:
		keep = append(keep, toggleLine)
		for i := errorStart; i >= 0 && i < len(tail) && len(keep) < limit; i++ {
			if i != toggleLine {
				keep = append(keep, i)
			}
		}
	case errorStart >= 0:
		for i := errorStart; i < len(tail) && len(keep) < limit; i++ {
			keep = append(keep, i)
		}
	default:
		for i := max(len(tail)-limit, 0); i < len(tail); i++ {
			keep = append(keep, i)
		}
	}
	if len(keep) < limit {
		for i := keep[0] - 1; i >= 0 && len(keep) < limit; i-- {
			keep = append([]int{i}, keep...)
		}
	}
	out := make([]string, 0, height)
	if withCue {
		out = append(out, cue)
	}
	for _, i := range keep {
		out = append(out, tail[i])
	}
	return out
}

func (m *Model) Footer(env overlay.Env) string {
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	var hints []footerHint
	switch m.page {
	case pageIntro:
		hints = []footerHint{{"enter start", 95}, {"esc close", 100}}
	case pageAPI:
		hints = []footerHint{{"↑/↓ choose", 80}, {"enter next", 95}, {"shift+tab back", 10}, {"esc back", 100}}
	case pageValidate:
		hints = []footerHint{{"r retry", 80}, {"enter next", 95}, {"shift+tab back", 10}, {"esc back", 100}}
	case pageReview:
		hints = []footerHint{{"ctrl+s save", 60}, {"enter save", 95}}
		switch m.validation {
		case validationFailed:
			hints = append(hints, footerHint{"r retry", 80})
		case validationIdle:
			hints = append(hints, footerHint{"r validate", 80})
		default:
			// A running or finished probe has nothing to retry yet.
		}
		hints = append(hints,
			footerHint{"x skip validation", 50}, footerHint{"shift+tab back", 10}, footerHint{"esc back", 100})
	case pageKey:
		reveal := "ctrl+r reveal"
		if m.revealKey {
			reveal = "ctrl+r hide"
		}
		hints = []footerHint{{"type to edit", 60}, {"enter next", 95}, {"esc back", 100}, {reveal, 70}, {"shift+tab back", 10}}
	default:
		hints = []footerHint{{"type to edit", 60}, {"enter next", 95}, {"shift+tab back", 10}, {"esc back", 100}}
	}
	return t.Faint.Render(fitHints(hints, max(env.Width, 1)))
}

// footerHint is one key hint. Higher priority hints survive narrow widths; the
// displayed order stays the order of the slice.
type footerHint struct {
	text     string
	priority int
}

// fitHints selects hints by priority until they fit width and joins the chosen
// ones in display order. Esc/back hints get the highest priority so narrow
// footers never end in a clipped "esc back". When nothing fits, the highest
// priority hint degrades to "esc".
func fitHints(hints []footerHint, width int) string {
	if width <= 0 || len(hints) == 0 {
		return ""
	}
	order := make([]int, len(hints))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return hints[order[a]].priority > hints[order[b]].priority
	})
	keep := make([]bool, len(hints))
	used := 0
	for _, index := range order {
		cost := xansi.StringWidth(hints[index].text)
		if used > 0 {
			cost += 3 // ", "
		}
		if used+cost <= width {
			keep[index] = true
			used += cost
		}
	}
	if used == 0 {
		best := hints[order[0]].text
		if strings.HasPrefix(best, "esc ") {
			best = "esc"
		}
		return clip(best, width)
	}
	parts := make([]string, 0, len(hints))
	for i, hint := range hints {
		if keep[i] {
			parts = append(parts, hint.text)
		}
	}
	return strings.Join(parts, ", ")
}

func (m *Model) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	if m.field() == nil || m.cursorHidden {
		return overlay.Cursor{}, false
	}
	width := max(env.Width, 1)
	if env.Height > 0 && m.cursorY >= env.Height {
		return overlay.Cursor{}, false
	}
	return overlay.Cursor{
		X: min(max(m.cursorX, 0), width-1), Y: max(m.cursorY, 0), Shape: tea.CursorBar,
	}, true
}

func (m *Model) pageTitle() string {
	switch m.page {
	case pageIntro:
		return "Set up a model"
	case pageProvider:
		return "Provider name"
	case pageBaseURL:
		return "Base URL"
	case pageAPI:
		return "API type"
	case pageKey:
		return "API key"
	case pageModels:
		return "Model ids"
	case pageValidate:
		return "Validate"
	default:
		return "Review and save"
	}
}

func (m *Model) configured() bool {
	_, _, err := m.opts.File.Lookup(m.opts.File.Model)
	return err == nil
}

func (m *Model) defaultRef() string {
	ids := m.modelIDs()
	if len(ids) == 0 {
		return "(missing)"
	}
	return m.orPlaceholder(m.providerName(), "provider") + "/" + ids[0]
}

func (m *Model) missingModels() []string {
	var missing []string
	for _, id := range m.modelIDs() {
		if !slices.Contains(m.probeIDs, id) {
			missing = append(missing, id)
		}
	}
	return missing
}

func (m *Model) orPlaceholder(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func (m *Model) maskKey(spec string) string {
	if spec == "" {
		return ""
	}
	if strings.HasPrefix(spec, "$") || strings.HasPrefix(spec, "!") {
		// References are not secrets; showing them lets the user verify what will be stored.
		return spec
	}
	return maskedKey
}

// shownKey is the value displayed in the API key field. A literal key is
// masked by default; ctrl+r reveals it on the key page only.
func (m *Model) shownKey(spec string) string {
	if m.revealKey {
		return spec
	}
	return m.maskKey(spec)
}

func (m *Model) keyDescription() string {
	spec := m.apiKeySpec()
	switch {
	case spec == "":
		return "(none)"
	case strings.HasPrefix(spec, "$"):
		return spec + " (environment)"
	case strings.HasPrefix(spec, "!"):
		return "! (command)"
	default:
		return m.maskKey(spec) + " (literal)"
	}
}

func (m *Model) keyKind() string {
	spec := m.apiKeySpec()
	switch {
	case spec == "":
		return "No key will be written."
	case strings.HasPrefix(spec, "$"):
		name := strings.Trim(strings.TrimPrefix(spec, "$"), "{}")
		return "Read from environment variable " + name + " at run time; the config stores the reference."
	case strings.HasPrefix(spec, "!"):
		return "Run the command at run time; the config stores the command, not its output."
	default:
		if m.revealKey {
			return "A literal key is revealed on this page; press ctrl+r to hide it. Review always masks it."
		}
		return "A literal key is stored in the config file. It is masked here; press ctrl+r to reveal it."
	}
}

func resolveKey(ctx context.Context, spec string) (string, error) {
	spec = strings.TrimSpace(spec)
	switch {
	case spec == "":
		return "", nil
	case strings.HasPrefix(spec, "$"):
		name := strings.Trim(strings.TrimPrefix(spec, "$"), "{}")
		if name == "" {
			return "", errors.New("API key: environment variable name is empty")
		}
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			return "", fmt.Errorf("API key: environment variable %s is empty", name)
		}
		return value, nil
	case strings.HasPrefix(spec, "!"):
		command := strings.TrimSpace(spec[1:])
		if command == "" {
			return "", errors.New("API key: command is empty")
		}
		ctx, cancel := context.WithTimeout(ctx, keyCommandTimeout)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/bin/sh", "-c", command).Output()
		if err != nil {
			return "", fmt.Errorf("API key command failed: %w", err)
		}
		key := strings.TrimSpace(string(out))
		if key == "" {
			return "", errors.New("API key command printed nothing")
		}
		return key, nil
	default:
		return spec, nil
	}
}

func (f *field) set(text string) {
	f.runes = []rune(text)
	f.cursor = len(f.runes)
}

func (f *field) text() string { return string(f.runes) }

func (f *field) insert(text string) {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	if text == "" {
		return
	}
	insert := []rune(text)
	f.runes = slices.Insert(f.runes, f.cursor, insert...)
	f.cursor += len(insert)
}

func (f *field) backspace() {
	if f.cursor == 0 {
		return
	}
	f.runes = slices.Delete(f.runes, f.cursor-1, f.cursor)
	f.cursor--
}

func (f *field) deleteForward() {
	if f.cursor >= len(f.runes) {
		return
	}
	f.runes = slices.Delete(f.runes, f.cursor, f.cursor+1)
}

func (f *field) move(delta int) {
	f.cursor = max(0, min(f.cursor+delta, len(f.runes)))
}

func (f *field) clear() {
	f.runes, f.cursor = nil, 0
}

func (f *field) deleteWord() {
	start := f.cursor
	for start > 0 && unicode.IsSpace(f.runes[start-1]) {
		start--
	}
	for start > 0 && !unicode.IsSpace(f.runes[start-1]) {
		start--
	}
	f.runes = slices.Delete(f.runes, start, f.cursor)
	f.cursor = start
}

func normalizeNewlines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func singleLine(text string) string {
	text = normalizeNewlines(text)
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(strings.ReplaceAll(lines[i], "\t", " "))
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func clip(line string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(line) <= width {
		return line
	}
	return xansi.Truncate(line, width, "…")
}

// fieldWindow shows a single-line field, scrolling horizontally so the caret stays visible.
func fieldWindow(shown string, cursor, avail int) (string, int) {
	if avail <= 0 {
		return "", 0
	}
	runes := []rune(shown)
	cursor = max(0, min(cursor, len(runes)))
	if len(runes) <= avail {
		return shown, cursor
	}
	start := 0
	if cursor >= avail {
		start = cursor - avail + 1
		if start > 0 {
			start++ // the leading ellipsis occupies one cell
		}
	}
	start = max(0, min(start, len(runes)-1))
	end := min(len(runes), start+avail)
	prefix, suffix := "", ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(runes) {
		suffix = "…"
	}
	for end > start && lipgloss.Width(prefix+string(runes[start:end])+suffix) > avail {
		end--
	}
	text := prefix + string(runes[start:end]) + suffix
	caret := cursor - start
	if prefix != "" {
		caret++
	}
	return text, max(0, min(caret, lipgloss.Width(text)))
}

// wrap breaks text into width-sized lines, splitting words longer than width.
func wrap(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	var lines []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			lines = append(lines, current.String())
			current.Reset()
		}
	}
	for _, word := range strings.Fields(text) {
		for lipgloss.Width(word) > width {
			flush()
			runes := []rune(word)
			take := 0
			for take < len(runes) && lipgloss.Width(string(runes[:take+1])) <= width {
				take++
			}
			if take == 0 {
				take = 1
			}
			lines = append(lines, string(runes[:take]))
			word = string(runes[take:])
		}
		switch {
		case word == "":
		case current.Len() == 0:
			current.WriteString(word)
		case lipgloss.Width(current.String())+1+lipgloss.Width(word) <= width:
			current.WriteString(" ")
			current.WriteString(word)
		default:
			flush()
			current.WriteString(word)
		}
	}
	flush()
	return lines
}
