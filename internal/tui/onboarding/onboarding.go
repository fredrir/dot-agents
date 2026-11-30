package onboarding

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/luaconfig"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/modelsdev"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
)

var popular = []string{"openai", "openrouter", "google", "deepseek", "xai", "mistral", "groq", "ollama", "lmstudio"}

const customID = "\x00custom"

type Options struct {
	File      config.File
	CachePath string
	AuthPath  string
	Catalog   func(context.Context) ([]modelsdev.Provider, error)
	Probe     func(context.Context, config.Provider, string) ([]string, error)
	Check     func() error
}

type step int

const (
	stepProviders step = iota
	stepChecking
	stepKey
	stepModels
	stepDefault
)

type probeState int

const (
	probeNone probeState = iota
	probeRunning
	probeOK
	probeFailed
)

type provider struct {
	id, name string
	baseURL  string
	api      string
	env      []string
	compat   config.Compat
	catalog  []modelsdev.Model
	existing *config.Provider
	key      string
	source   string
	custom   bool

	state     probeState
	probedFor string
	seq       int
	listed    []string
	probeErr  error
}

func (p *provider) local() bool { return modelsdev.IsLocal(p.baseURL) }

func (p *provider) target() string { return p.key + "\x00" + p.baseURL }

func (p *provider) authFailed() bool {
	var failure *models.HTTPError
	return p.state == probeFailed && errors.As(p.probeErr, &failure) &&
		(failure.StatusCode == http.StatusUnauthorized || failure.StatusCode == http.StatusForbidden)
}

type choice struct {
	p                *provider
	model            config.Model
	reasoningContent bool
	stable           bool
	configured       bool
}

func (c choice) ref() string { return c.p.id + "/" + c.model.ID }

type Model struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	step   step

	loading bool
	loadErr error
	blocked error

	providers    []*provider
	custom       *provider
	providerList checklist

	selected []*provider
	queue    []*provider
	current  int

	url, key   field
	focusURL   bool
	keyErr     string
	keyRefused string
	checking   bool
	err        string

	choices     []*choice
	modelList   checklist
	modelChecks map[string]bool
	defaultList checklist

	cursorX, cursorY int
	cursorOn         bool
}

type catalogMsg struct {
	providers []modelsdev.Provider
	err       error
}

type checkMsg struct{ err error }

type probeMsg struct {
	p   *provider
	seq int
	ids []string
	err error
}

func OptionsFor(file config.File, layout paths.Layout) Options {
	opts := Options{File: file}
	if layout.Home != "" {
		opts.CachePath = filepath.Join(layout.Home, "models.dev.json")
		opts.AuthPath = filepath.Join(filepath.Dir(layout.Home), "auth.json")
	}
	return opts
}

func New(opts Options) *Model {
	if opts.Catalog == nil {
		path := opts.CachePath
		opts.Catalog = func(ctx context.Context) ([]modelsdev.Provider, error) { return modelsdev.Load(ctx, path) }
	}
	if opts.Probe == nil {
		opts.Probe = func(ctx context.Context, p config.Provider, key string) ([]string, error) {
			return models.Probe(ctx, p, key, "")
		}
	}
	if opts.Check == nil {
		opts.Check = func() error { _, err := luaconfig.Interpreter(); return err }
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Model{
		opts: opts, ctx: ctx, cancel: cancel, loading: true,
		providerList: checklist{multi: true}, modelList: checklist{multi: true},
		modelChecks: map[string]bool{},
	}
	m.custom = &provider{id: customID, name: "Custom", api: config.APICompletions, custom: true}
	m.build(nil)
	return m
}

func (m *Model) Init() tea.Cmd {
	ctx, load, check := m.ctx, m.opts.Catalog, m.opts.Check
	return tea.Batch(
		func() tea.Msg { providers, err := load(ctx); return catalogMsg{providers, err} },
		func() tea.Msg { return checkMsg{check()} },
	)
}

func (m *Model) Close() { m.cancel() }

func (m *Model) Busy() bool {
	return m.loading || m.checking || m.step == stepChecking
}

func (m *Model) Kind() overlay.Kind { return overlay.Center }

func (m *Model) Title() string {
	switch m.step {
	case stepKey:
		if p := m.keyProvider(); p != nil && !p.custom {
			return p.name
		}
		return "Custom provider"
	case stepModels:
		return "Models"
	case stepDefault:
		return "Default model"
	default:
		return "Providers"
	}
}

func (m *Model) build(catalog []modelsdev.Provider) {
	auth := readPiAuth(m.opts.AuthPath)
	first := len(m.opts.File.Providers) == 0
	byID := map[string]*provider{}
	var out []*provider
	for _, name := range sortedNames(m.opts.File.Providers) {
		cfg := m.opts.File.Providers[name]
		p := &provider{
			id: name, name: name, baseURL: cfg.BaseURL, api: cfg.API, compat: cfg.Compat,
			existing: &cfg, key: cfg.APIKey, source: sourceConfig,
		}
		byID[name] = p
		out = append(out, p)
	}
	for _, c := range catalog {
		if p, ok := byID[c.ID]; ok {
			p.name, p.env, p.catalog = c.Name, c.Env, c.Models
			continue
		}
		p := &provider{
			id: c.ID, name: c.Name, baseURL: c.BaseURL, api: c.API, env: c.Env,
			compat: c.Compat, catalog: c.Models,
		}
		p.key, p.source = detectKey(p.id, p.env, auth)
		if p.source == "" && p.local() {
			p.source = sourceLocal
		}
		byID[c.ID] = p
		out = append(out, p)
	}
	rank := func(p *provider) int {
		switch {
		case p.existing != nil:
			return 0
		case p.source == sourceEnv || p.source == sourcePi:
			return 1
		case slices.Contains(popular, p.id):
			return 2
		}
		return 3
	}
	slices.SortStableFunc(out, func(a, b *provider) int {
		if c := rank(a) - rank(b); c != 0 {
			return c
		}
		if ia, ib := slices.Index(popular, a.id), slices.Index(popular, b.id); ia != ib {
			return ia - ib
		}
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	m.providers = out
	prechecked := map[*provider]bool{}
	if first {
		claimed := map[string]bool{}
		shortest := slices.Clone(out)
		slices.SortStableFunc(shortest, func(a, b *provider) int { return len(a.id) - len(b.id) })
		for _, p := range shortest {
			if (p.source == sourceEnv || p.source == sourcePi) && !claimed[p.key] {
				claimed[p.key], prechecked[p] = true, true
			}
		}
	}
	rows := make([]row, 0, len(out)+1)
	for _, p := range out {
		checked := p.existing != nil || prechecked[p]
		rows = append(rows, row{
			id: p.id, title: p.name, tag: p.source, checked: checked,
			search: strings.ToLower(p.id + " " + p.name),
		})
	}
	rows = append(rows, row{id: customID, title: m.custom.name, search: "custom"})
	m.providerList.setRows(rows)
}

func (m *Model) provider(id string) *provider {
	if id == customID {
		return m.custom
	}
	for _, p := range m.providers {
		if p.id == id {
			return p
		}
	}
	return nil
}

func (m *Model) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case catalogMsg:
		m.loading = false
		m.loadErr = msg.err
		if msg.err == nil {
			m.build(msg.providers)
		} else {
			m.build(modelsdev.Local())
		}
		return overlay.Event{}, nil, true
	case checkMsg:
		m.blocked = msg.err
		return overlay.Event{}, nil, true
	case probeMsg:
		return m.onProbe(msg)
	case tea.PasteMsg:
		m.paste(msg.Content)
		return overlay.Event{}, nil, true
	case tea.KeyPressMsg:
		return m.onKey(msg)
	}
	return overlay.Event{}, nil, false
}

func (m *Model) paste(text string) {
	switch m.step {
	case stepProviders:
		m.providerList.paste(text)
	case stepModels:
		m.modelList.paste(text)
	case stepKey:
		if m.checking {
			return
		}
		m.keyErr, m.keyRefused = "", ""
		m.activeField().insert(strings.ReplaceAll(singleLine(text), " ", ""))
	default:
	}
}

func (m *Model) onKey(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	m.err = ""
	if msg.String() == "ctrl+c" {
		m.Close()
		return overlay.Close(), nil, true
	}
	if m.blocked != nil {
		if msg.String() == "esc" || msg.String() == "enter" {
			m.Close()
			return overlay.Close(), nil, true
		}
		return overlay.Event{}, nil, true
	}
	switch m.step {
	case stepProviders:
		switch msg.String() {
		case "esc":
			if m.providerList.filter.text() != "" {
				m.providerList.filter.set("")
				m.providerList.refilter()
				return overlay.Event{}, nil, true
			}
			m.Close()
			return overlay.Close(), nil, true
		case "enter":
			return overlay.Event{}, m.confirmProviders(), true
		}
		if m.loading {
			if m.providerList.filter.edit(msg) {
				m.providerList.refilter()
			}
			return overlay.Event{}, nil, true
		}
		m.providerList.key(msg)
	case stepChecking:
		if msg.String() == "esc" {
			m.step = stepProviders
		}
	case stepKey:
		return m.keyStep(msg)
	case stepModels:
		switch msg.String() {
		case "esc":
			if m.modelList.filter.text() != "" {
				m.modelList.filter.set("")
				m.modelList.refilter()
				return overlay.Event{}, nil, true
			}
			m.rememberChecks()
			m.backFromModels()
			return overlay.Event{}, nil, true
		case "enter":
			return m.confirmModels()
		}
		m.modelList.key(msg)
	case stepDefault:
		switch msg.String() {
		case "esc":
			m.step = stepModels
			return overlay.Event{}, nil, true
		case "enter":
			m.defaultList.pick()
			if r, ok := m.defaultList.current(); ok {
				return m.finish(r.id)
			}
			return overlay.Event{}, nil, true
		}
		m.defaultList.key(msg)
	}
	return overlay.Event{}, nil, true
}

func (m *Model) confirmProviders() tea.Cmd {
	if m.loading {
		return nil
	}
	m.providerList.pick()
	m.providerList.filter.set("")
	m.providerList.refilter()
	m.selected = m.selected[:0]
	for _, r := range m.providerList.rows {
		if r.checked {
			if p := m.provider(r.id); p != nil {
				m.selected = append(m.selected, p)
			}
		}
	}
	if len(m.selected) == 0 {
		return nil
	}
	m.step = stepChecking
	var cmds []tea.Cmd
	for _, p := range m.selected {
		if p.custom || (p.key == "" && !p.local()) {
			continue
		}
		if p.state == probeNone || p.probedFor != p.target() {
			cmds = append(cmds, m.probe(p))
		}
	}
	m.afterChecking()
	return tea.Batch(cmds...)
}

func (m *Model) probe(p *provider) tea.Cmd {
	p.seq++
	p.state = probeRunning
	p.probedFor = p.target()
	p.listed, p.probeErr = nil, nil
	seq, spec, ctx, probe := p.seq, p.key, m.ctx, m.opts.Probe
	cfg := config.Provider{API: p.api, BaseURL: p.baseURL}
	if p.existing != nil {
		cfg.Headers = p.existing.Headers
	}
	return func() tea.Msg {
		key, err := resolveKey(ctx, spec)
		if err != nil {
			return probeMsg{p: p, seq: seq, err: err}
		}
		ids, err := probe(ctx, cfg, key)
		return probeMsg{p: p, seq: seq, ids: ids, err: err}
	}
}

func (m *Model) onProbe(msg probeMsg) (overlay.Event, tea.Cmd, bool) {
	p := msg.p
	if p == nil || msg.seq != p.seq {
		return overlay.Event{}, nil, true
	}
	if msg.err != nil {
		p.state, p.probeErr = probeFailed, msg.err
	} else {
		p.state, p.listed = probeOK, msg.ids
	}
	switch m.step {
	case stepChecking:
		m.afterChecking()
	case stepKey:
		if p != m.keyProvider() || !m.checking {
			break
		}
		m.checking = false
		if p.state == probeOK {
			m.nextKey()
			break
		}
		m.keyErr = shortError(p.probeErr)
		m.keyRefused = p.target()
	default:
	}
	return overlay.Event{}, nil, true
}

func (m *Model) afterChecking() {
	if m.step != stepChecking {
		return
	}
	for _, p := range m.selected {
		if p.state == probeRunning {
			return
		}
	}
	m.queue = m.queue[:0]
	for _, p := range m.selected {
		if p.custom || (p.key == "" && !p.local()) || p.authFailed() {
			m.queue = append(m.queue, p)
		}
	}
	if len(m.queue) > 0 {
		m.enterKey(0)
		return
	}
	m.enterModels()
}

func (m *Model) keyProvider() *provider {
	if m.current < 0 || m.current >= len(m.queue) {
		return nil
	}
	return m.queue[m.current]
}

func (m *Model) enterKey(index int) {
	m.step, m.current = stepKey, index
	p := m.queue[index]
	m.url.prefill(p.baseURL)
	m.url.pristine = false
	m.key.prefill(p.key)
	m.focusURL = p.custom && p.baseURL == ""
	m.keyErr, m.keyRefused, m.checking = "", "", false
	if p.authFailed() {
		m.keyErr, m.keyRefused = shortError(p.probeErr), p.target()
	}
}

func (m *Model) activeField() *field {
	if m.focusURL {
		return &m.url
	}
	return &m.key
}

func (m *Model) keyStep(msg tea.KeyPressMsg) (overlay.Event, tea.Cmd, bool) {
	p := m.keyProvider()
	if p == nil {
		return overlay.Event{}, nil, true
	}
	switch msg.String() {
	case "esc":
		m.checking = false
		p.seq++
		if p.state == probeRunning {
			p.state = probeNone
		}
		if m.current > 0 {
			m.enterKey(m.current - 1)
		} else {
			m.step = stepProviders
		}
		return overlay.Event{}, nil, true
	case "tab", "shift+tab", "up", "down":
		if p.custom {
			m.focusURL = !m.focusURL
		}
		return overlay.Event{}, nil, true
	case "enter":
		if p.custom && m.focusURL {
			if err := checkURL(m.url.text()); err != nil {
				m.keyErr = err.Error()
				return overlay.Event{}, nil, true
			}
			m.focusURL = false
			return overlay.Event{}, nil, true
		}
		return overlay.Event{}, m.submitKey(p), true
	}
	if m.checking {
		return overlay.Event{}, nil, true
	}
	before := m.activeField().text()
	m.activeField().edit(msg)
	if m.activeField().text() != before {
		m.keyErr, m.keyRefused = "", ""
	}
	return overlay.Event{}, nil, true
}

func (m *Model) submitKey(p *provider) tea.Cmd {
	if m.checking {
		return nil
	}
	if p.custom {
		raw := strings.TrimSpace(m.url.text())
		if err := checkURL(raw); err != nil {
			m.keyErr, m.focusURL = err.Error(), true
			return nil
		}
		if p.baseURL != raw || p.id == customID {
			p.baseURL = raw
			p.id = m.customName(raw)
			p.name = p.id
		}
	}
	spec := strings.TrimSpace(m.key.text())
	if spec == "" && !p.local() {
		m.keyErr = "key required"
		return nil
	}
	p.key = spec
	if m.keyRefused != "" && m.keyRefused == p.target() {
		m.nextKey()
		return nil
	}
	m.keyErr, m.checking = "", true
	return m.probe(p)
}

func (m *Model) nextKey() {
	if m.current+1 < len(m.queue) {
		m.enterKey(m.current + 1)
		return
	}
	m.enterModels()
}

func checkURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("http(s) URL required")
	}
	return nil
}

func (m *Model) customName(raw string) string {
	parsed, _ := url.Parse(raw)
	base := "custom"
	if parsed != nil {
		host := parsed.Hostname()
		labels := strings.Split(host, ".")
		switch {
		case modelsdev.IsLocal(raw):
			base = "local"
		case len(labels) >= 2 && numeric(labels):
		case len(labels) >= 2:
			base = labels[len(labels)-2]
		case host != "":
			base = labels[0]
		}
	}
	base = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return -1
	}, base)
	base = cmp.Or(base, "custom")
	taken := func(name string) bool {
		return slices.ContainsFunc(m.providers, func(p *provider) bool { return p.id == name })
	}
	name := base
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	return name
}

func numeric(labels []string) bool {
	for _, label := range labels {
		for _, r := range label {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func (m *Model) backFromModels() {
	if len(m.queue) > 0 {
		m.enterKey(len(m.queue) - 1)
		return
	}
	m.step = stepProviders
}

func (m *Model) rememberChecks() {
	for i, r := range m.modelList.rows {
		if r.kind == rowItem {
			m.modelChecks[m.choices[i].ref()] = r.checked
		}
	}
}

func (m *Model) enterModels() {
	m.step = stepModels
	m.choices = m.choices[:0]
	var rows []row
	add := func(r row, c *choice) {
		rows = append(rows, r)
		m.choices = append(m.choices, c)
	}
	for _, p := range m.selected {
		options := m.options(p)
		if len(m.selected) > 1 {
			add(row{kind: rowHeader, title: p.name}, nil)
		}
		if len(options) == 0 {
			note := "no models"
			if p.state == probeFailed {
				note = "✗ " + shortError(p.probeErr)
			}
			add(row{kind: rowNote, title: note}, nil)
			continue
		}
		pre := preselect(p, options)
		for i, c := range options {
			checked, seen := m.modelChecks[c.ref()]
			if !seen {
				checked = c.configured || i == pre
			}
			add(row{
				id: c.ref(), title: cmp.Or(c.model.Name, c.model.ID), tag: contextLabel(c.model.ContextWindow),
				search: strings.ToLower(c.model.ID + " " + p.name + " " + p.id), checked: checked,
			}, c)
		}
	}
	m.modelList.filter.set("")
	m.modelList.setRows(rows)
}

func (m *Model) options(p *provider) []*choice {
	var out []*choice
	seen := map[string]bool{}
	if p.existing != nil && p.baseURL == p.existing.BaseURL {
		for _, model := range p.existing.Models {
			out = append(out, &choice{p: p, model: model, stable: true, configured: true})
			seen[model.ID] = true
		}
	}
	listed := map[string]bool{}
	for _, id := range p.listed {
		listed[id] = true
	}
	catalog := p.catalog
	if p.state == probeOK && len(p.listed) > 0 {
		filtered := slices.DeleteFunc(slices.Clone(catalog), func(c modelsdev.Model) bool { return !listed[c.ID] })
		if len(filtered) > 0 || len(catalog) == 0 {
			catalog = filtered
		}
	}
	for _, c := range catalog {
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		out = append(out, &choice{
			p: p, stable: c.Stable, reasoningContent: c.ReasoningContent,
			model: config.Model{ID: c.ID, Name: c.Name, ContextWindow: c.Context, Thinking: slices.Clone(c.Thinking)},
		})
	}
	if len(p.catalog) == 0 {
		ids := slices.Clone(p.listed)
		slices.Sort(ids)
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				out = append(out, &choice{p: p, model: config.Model{ID: id}, stable: true})
			}
		}
	}
	return out
}

func preselect(p *provider, options []*choice) int {
	if p.existing != nil && len(p.existing.Models) > 0 {
		return -1
	}
	for i, c := range options {
		if c.stable {
			return i
		}
	}
	return 0
}

func (m *Model) checkedChoices() []*choice {
	var out []*choice
	for i, r := range m.modelList.rows {
		if r.kind == rowItem && r.checked {
			out = append(out, m.choices[i])
		}
	}
	return out
}

func (m *Model) confirmModels() (overlay.Event, tea.Cmd, bool) {
	m.modelList.pick()
	m.modelList.filter.set("")
	m.modelList.refilter()
	m.rememberChecks()
	chosen := m.checkedChoices()
	switch len(chosen) {
	case 0:
		return overlay.Event{}, nil, true
	case 1:
		return m.finish(chosen[0].ref())
	}
	rows := make([]row, 0, len(chosen))
	for _, c := range chosen {
		tag := ""
		if len(m.selected) > 1 {
			tag = c.p.name
		}
		rows = append(rows, row{
			id: c.ref(), title: cmp.Or(c.model.Name, c.model.ID), tag: tag,
			search: strings.ToLower(c.model.ID + " " + c.p.name),
		})
	}
	m.defaultList = checklist{}
	m.defaultList.setRows(rows)
	m.defaultList.focusID(m.opts.File.Model)
	m.step = stepDefault
	return overlay.Event{}, nil, true
}

func (m *Model) finish(defaultRef string) (overlay.Event, tea.Cmd, bool) {
	providers := map[string]config.Provider{}
	for _, c := range m.checkedChoices() {
		p := c.p
		cfg, ok := providers[p.id]
		if !ok {
			cfg = config.Provider{API: p.api, BaseURL: p.baseURL, APIKey: p.key, Compat: p.compat}
			if p.existing != nil {
				cfg.Headers = p.existing.Headers
			}
		}
		cfg.Compat.ReasoningContent = cfg.Compat.ReasoningContent || c.reasoningContent
		cfg.Models = append(cfg.Models, c.model)
		providers[p.id] = cfg
	}
	file := config.File{Model: defaultRef, Thinking: m.opts.File.Thinking, Providers: providers}
	file.Subagents = pruneSubagents(m.opts.File.Subagents, file)
	if err := file.Validate(); err != nil {
		m.err = singleLine(err.Error())
		return overlay.Event{}, nil, true
	}
	return overlay.Event{Kind: "save", Data: file}, nil, true
}

func (m *Model) Fail(detail string) { m.err = singleLine(detail) }

func pruneSubagents(raw json.RawMessage, file config.File) json.RawMessage {
	var fields map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	var ref string
	if json.Unmarshal(fields["defaultModel"], &ref) != nil || ref == "" {
		return raw
	}
	if _, _, err := file.Lookup(ref); err == nil {
		return raw
	}
	delete(fields, "defaultModel")
	pruned, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return pruned
}

func shortError(err error) string {
	if err == nil {
		return ""
	}
	var failure *models.HTTPError
	if errors.As(err, &failure) {
		return failure.Status
	}
	return singleLine(err.Error())
}

func contextLabel(tokens int64) string {
	switch {
	case tokens <= 0:
		return ""
	case tokens >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1_000_000), ".0") + "M"
	default:
		return fmt.Sprintf("%dk", (tokens+500)/1000)
	}
}

func sortedNames[V any](values map[string]V) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
