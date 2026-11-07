package onboarding_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/tui/onboarding"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// The provider the fill helper types: a fixed completions base URL and model.
const (
	onboardingTestBaseURL = "https://example.test/v1"
	onboardingTestModels  = "model-a"
)

func render(m *onboarding.Model, width int) []string {
	return m.Render(overlay.Env{Width: width, Height: 40, Theme: theme.New(true)})
}

func view(m *onboarding.Model, width int) string {
	return strings.Join(render(m, width), "\n")
}

func cook(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var messages []tea.Msg
		for _, child := range batch {
			messages = append(messages, cook(child)...)
		}
		return messages
	}
	return []tea.Msg{msg}
}

// send handles a message and runs immediate commands, feeding probe results back into the
// wizard. Validation commands are synchronous in tests, so no timers are involved.
func send(t *testing.T, m *onboarding.Model, msg tea.Msg) []overlay.Event {
	t.Helper()
	event, cmd, _ := m.Handle(msg)
	var events []overlay.Event
	if event.Kind != "" {
		events = append(events, event)
	}
	for _, result := range cook(cmd) {
		next, _, _ := m.Handle(result)
		if next.Kind != "" {
			events = append(events, next)
		}
	}
	return events
}

func press(t *testing.T, m *onboarding.Model, code rune) []overlay.Event {
	t.Helper()
	return send(t, m, tea.KeyPressMsg{Code: code})
}

func enter(t *testing.T, m *onboarding.Model) {
	t.Helper()
	press(t, m, tea.KeyEnter)
}

func typeText(t *testing.T, m *onboarding.Model, text string) {
	t.Helper()
	runes := []rune(text)
	require.NotEmpty(t, runes)
	send(t, m, tea.KeyPressMsg{Code: runes[0], Text: text})
}

func tabBack(t *testing.T, m *onboarding.Model) {
	t.Helper()
	send(t, m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
}

func ctrlS(t *testing.T, m *onboarding.Model) []overlay.Event {
	t.Helper()
	return send(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
}

func ctrlR(t *testing.T, m *onboarding.Model) {
	t.Helper()
	send(t, m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
}

func assertWidth(t *testing.T, m *onboarding.Model, width int) {
	t.Helper()
	for _, line := range render(m, width) {
		require.LessOrEqual(t, lipgloss.Width(line), width, "line %q exceeds width %d", line, width)
	}
	footer := m.Footer(overlay.Env{Width: width, Height: 40, Theme: theme.New(true)})
	require.LessOrEqual(t, lipgloss.Width(footer), width)
}

// fill reaches the validation page, choosing the completions API and pressing enter at each step.
func fill(t *testing.T, m *onboarding.Model, key string) {
	t.Helper()
	enter(t, m) // intro -> provider
	typeText(t, m, "acme")
	enter(t, m) // -> base URL
	typeText(t, m, onboardingTestBaseURL)
	enter(t, m) // -> API type
	press(t, m, tea.KeyDown)
	enter(t, m) // -> API key
	typeText(t, m, key)
	enter(t, m) // -> models
	typeText(t, m, onboardingTestModels)
	enter(t, m) // -> validate, starts the probe
}

func TestWizardSavesProviderAndDefaultModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dot-agents", "settings.json")
	var gotProvider config.Provider
	var gotKey string
	m := onboarding.New(onboarding.Options{
		Path: path,
		Probe: func(_ context.Context, provider config.Provider, key string) ([]string, error) {
			gotProvider, gotKey = provider, key
			return []string{"model-b", "model-a"}, nil
		},
	})

	intro := view(m, 120)
	require.Contains(t, intro, "No model configured")
	require.Contains(t, intro, path)
	require.Contains(t, intro, "OpenAI-compatible")

	enter(t, m)
	require.Contains(t, view(m, 80), "Provider name")
	typeText(t, m, "acme")
	enter(t, m)
	require.Contains(t, view(m, 80), "Base URL")
	typeText(t, m, "https://example.test/v1")
	enter(t, m)
	require.Contains(t, view(m, 80), "API type")
	press(t, m, tea.KeyDown)
	enter(t, m)
	require.Contains(t, view(m, 80), "API key")
	typeText(t, m, "sk-live-secret")

	keyPage := view(m, 80)
	require.NotContains(t, keyPage, "sk-live-secret", "the literal key must never be rendered")
	require.Contains(t, keyPage, "•")
	cursor, ok := m.Cursor(overlay.Env{Width: 80, Theme: theme.New(true)})
	require.True(t, ok)
	require.Less(t, cursor.X, 80)
	require.Greater(t, cursor.Y, 0)

	enter(t, m)
	require.Contains(t, view(m, 80), "Model ids")
	typeText(t, m, "model-a, model-b")
	enter(t, m)

	validating := view(m, 80)
	require.Contains(t, validating, "✓ connected")
	require.Contains(t, validating, "model-a")
	require.Contains(t, validating, "2 models listed")
	require.Equal(t, config.APICompletions, gotProvider.API)
	require.Equal(t, "https://example.test/v1", gotProvider.BaseURL)
	require.Equal(t, "sk-live-secret", gotKey)

	enter(t, m)
	review := view(m, 120)
	require.Contains(t, review, "Review and save")
	require.Contains(t, review, path)
	require.Contains(t, review, "acme/model-a")
	require.NotContains(t, review, "sk-live-secret")
	require.Contains(t, review, "Validation: passed")

	events := ctrlS(t, m)
	require.Len(t, events, 1)
	require.Equal(t, "save", events[0].Kind)
	file, ok := events[0].Data.(config.File)
	require.True(t, ok, "save event carries config.File")
	require.NoError(t, file.Validate())
	require.Equal(t, "acme/model-a", file.Model)
	require.Empty(t, file.Thinking)
	require.Len(t, file.Providers, 1)
	provider := file.Providers["acme"]
	require.Equal(t, config.APICompletions, provider.API)
	require.Equal(t, "https://example.test/v1", provider.BaseURL)
	require.Equal(t, "sk-live-secret", provider.APIKey)
	require.Equal(t, []config.Model{{ID: "model-a"}, {ID: "model-b"}}, provider.Models)
}

func TestWizardPrefillsExistingConfigAndPreservesOtherProviders(t *testing.T) {
	t.Setenv("NTNU_KEY", "resolved-secret")
	path := filepath.Join(t.TempDir(), "settings.json")
	existing := config.File{
		Model: "ntnu/deep/model", Thinking: "high",
		Providers: map[string]config.Provider{
			"ntnu": {
				API: config.APIResponses, BaseURL: "https://llm.example.test/v1", APIKey: "$NTNU_KEY",
				Models: []config.Model{{ID: "deep/model", ContextWindow: 1000}, {ID: "deep/other"}},
			},
			"other": {
				API: config.APICompletions, BaseURL: "https://other.example.test/v1",
				Models: []config.Model{{ID: "x"}},
			},
		},
		Subagents: json.RawMessage(`{"maxDepth":3}`),
	}
	var gotKey string
	m := onboarding.New(onboarding.Options{
		Path: path, File: existing,
		Probe: func(_ context.Context, _ config.Provider, key string) ([]string, error) {
			gotKey = key
			return []string{"deep/model", "deep/other"}, nil
		},
	})

	require.Contains(t, view(m, 80), "already configured")
	enter(t, m)
	require.Contains(t, view(m, 80), "ntnu")
	assertWidth(t, m, 60)
	enter(t, m)
	require.Contains(t, view(m, 80), "https://llm.example.test/v1")
	enter(t, m)
	require.Contains(t, view(m, 80), "› OpenAI responses")
	enter(t, m)
	keyPage := view(m, 80)
	require.Contains(t, keyPage, "$NTNU_KEY")
	require.NotContains(t, keyPage, "resolved-secret")
	enter(t, m)
	require.Contains(t, view(m, 80), "deep/model, deep/other")
	enter(t, m)
	require.Equal(t, "resolved-secret", gotKey)
	require.Contains(t, view(m, 80), "✓ connected")
	enter(t, m)
	events := ctrlS(t, m)
	require.Len(t, events, 1)
	file, ok := events[0].Data.(config.File)
	require.True(t, ok)
	require.Equal(t, "ntnu/deep/model", file.Model)
	require.Equal(t, "high", file.Thinking)
	require.Len(t, file.Providers, 2)
	require.Equal(t, config.APICompletions, file.Providers["other"].API)
	provider := file.Providers["ntnu"]
	require.Equal(t, "$NTNU_KEY", provider.APIKey)
	require.Equal(t, int64(1000), provider.Models[0].ContextWindow, "existing model metadata is kept")
	require.JSONEq(t, `{"maxDepth":3}`, string(file.Subagents))
}

func TestValidationFailureShowsErrorAndRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	calls := 0
	m := onboarding.New(onboarding.Options{
		Path: path,
		Probe: func(context.Context, config.Provider, string) ([]string, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("401 Unauthorized: bad key")
			}
			return []string{"model-a"}, nil
		},
	})

	fill(t, m, "bad-key")
	require.Equal(t, 1, calls)
	failed := view(m, 80)
	require.Contains(t, failed, "could not validate")
	require.Contains(t, failed, "401 Unauthorized: bad key")
	require.Contains(t, failed, "retry")
	require.Contains(t, m.Footer(overlay.Env{Width: 80, Theme: theme.New(true)}), "r retry")

	send(t, m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	require.Equal(t, 2, calls)
	require.Contains(t, view(m, 80), "✓ connected")

	enter(t, m)
	require.Contains(t, view(m, 80), "Validation: passed")
	events := ctrlS(t, m)
	require.Len(t, events, 1)
	require.Equal(t, "save", events[0].Kind)
}

func TestReviewBlocksSaveUntilValidatedOrToggled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	m := onboarding.New(onboarding.Options{
		Path: path,
		Probe: func(context.Context, config.Provider, string) ([]string, error) {
			return nil, errors.New("connection refused")
		},
	})

	fill(t, m, "sk-test")
	enter(t, m) // failed validation -> review
	require.Contains(t, view(m, 80), "Validation: failed")
	require.Contains(t, view(m, 80), "[ ] save without validating")

	events := ctrlS(t, m)
	require.Empty(t, events, "save must be blocked after a failed validation")
	blocked := view(m, 80)
	require.Contains(t, blocked, "save without validating")
	require.Contains(t, blocked, "validation failed")

	send(t, m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	require.Contains(t, view(m, 80), "[x] save without validating")
	require.Contains(t, view(m, 80), "may write a key or endpoint that does not work")

	events = ctrlS(t, m)
	require.Len(t, events, 1)
	require.Equal(t, "save", events[0].Kind)
	file, ok := events[0].Data.(config.File)
	require.True(t, ok)
	require.NoError(t, file.Validate())
	require.Equal(t, "acme/model-a", file.Model)
}

func TestBackNavigationAndEscapeOnIntro(t *testing.T) {
	m := onboarding.New(onboarding.Options{Path: filepath.Join(t.TempDir(), "settings.json")})

	enter(t, m) // provider
	require.Contains(t, view(m, 80), "Step 1 of 7")
	typeText(t, m, "acme")
	enter(t, m) // base
	require.Contains(t, view(m, 80), "Step 2 of 7")
	require.Contains(t, view(m, 80), "Base URL")
	typeText(t, m, "https://example.test/v1")

	tabBack(t, m) // base -> provider
	require.Contains(t, view(m, 80), "Step 1 of 7")
	require.Contains(t, view(m, 80), "Provider name")
	enter(t, m) // provider -> base again
	enter(t, m) // base -> API
	enter(t, m) // API -> key
	require.Contains(t, view(m, 80), "Step 4 of 7")
	press(t, m, tea.KeyEsc)
	require.Contains(t, view(m, 80), "Step 3 of 7")
	require.Contains(t, view(m, 80), "API type")
	press(t, m, tea.KeyEsc)
	require.Contains(t, view(m, 80), "Step 2 of 7")
	press(t, m, tea.KeyEsc)
	require.Contains(t, view(m, 80), "Step 1 of 7")
	press(t, m, tea.KeyEsc)
	require.Contains(t, view(m, 80), "No model configured")

	events := press(t, m, tea.KeyEsc)
	require.Len(t, events, 1)
	require.Equal(t, "close", events[0].Kind)
}

func TestLiteralKeyMaskIsFixedWidthAndCanBeRevealed(t *testing.T) {
	m := onboarding.New(onboarding.Options{Path: filepath.Join(t.TempDir(), "settings.json")})
	key := strings.Repeat("k", 120)
	fillToKey(t, m, key)
	assertWidth(t, m, 40)

	lines := render(m, 40)
	text := strings.Join(lines, "\n")
	require.Equal(t, 8, strings.Count(text, "•"), "the mask must not reveal the key length")
	require.NotContains(t, text, key)
	require.Contains(t, m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}), "ctrl+r reveal")

	cursor, ok := m.Cursor(overlay.Env{Width: 40, Theme: theme.New(true)})
	require.True(t, ok)
	require.Less(t, cursor.X, 40)
	require.GreaterOrEqual(t, cursor.Y, 0)
	require.Less(t, cursor.Y, len(lines))

	ctrlR(t, m)
	revealed := view(m, 40)
	require.NotContains(t, revealed, strings.Repeat("•", 8), "ctrl+r reveals the literal key")
	require.Contains(t, revealed, "kkkk")
	require.Contains(t, m.Footer(overlay.Env{Width: 40, Theme: theme.New(true)}), "ctrl+r hide")
	assertWidth(t, m, 40)

	ctrlR(t, m)
	require.Equal(t, 8, strings.Count(view(m, 40), "•"), "ctrl+r hides the key again")
	require.NotContains(t, view(m, 40), key)
}

func TestReviewRetriesFailedValidation(t *testing.T) {
	calls := 0
	m := onboarding.New(onboarding.Options{
		Path: filepath.Join(t.TempDir(), "settings.json"),
		Probe: func(context.Context, config.Provider, string) ([]string, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("401 Unauthorized: bad key")
			}
			return []string{"model-a"}, nil
		},
	})

	fill(t, m, "bad-key")
	enter(t, m) // failed validation -> review
	require.Contains(t, view(m, 80), "Validation: failed")

	footer := m.Footer(overlay.Env{Width: 80, Theme: theme.New(true)})
	require.Contains(t, footer, "r retry")
	require.Contains(t, footer, "esc back")

	// The footer keeps esc back at narrow widths instead of clipping its tail.
	narrow := m.Footer(overlay.Env{Width: 20, Theme: theme.New(true)})
	require.Contains(t, narrow, "esc back")
	require.LessOrEqual(t, lipgloss.Width(narrow), 20)

	press(t, m, 'r')
	require.Equal(t, 2, calls)
	require.Contains(t, view(m, 80), "Validation: passed")
	require.NotContains(t, m.Footer(overlay.Env{Width: 80, Theme: theme.New(true)}), "r retry")
}

func TestSmallWidthKeepsRenderedLinesInsideTheBox(t *testing.T) {
	m := onboarding.New(onboarding.Options{Path: "/home/somebody/.config/dot-agents/settings.json"})
	for _, width := range []int{24, 12} {
		assertWidth(t, m, width)
	}
	enter(t, m)
	typeText(t, m, strings.Repeat("provider", 8))
	assertWidth(t, m, 12)
	enter(t, m)
	typeText(t, m, "https://very-long.example.test/a/very/long/v1/path")
	assertWidth(t, m, 12)
	enter(t, m)
	enter(t, m)
	typeText(t, m, "sk-"+strings.Repeat("x", 80))
	assertWidth(t, m, 12)
	cursor, ok := m.Cursor(overlay.Env{Width: 12, Theme: theme.New(true)})
	require.True(t, ok)
	require.Less(t, cursor.X, 12)
}

func fillToKey(t *testing.T, m *onboarding.Model, key string) {
	t.Helper()
	enter(t, m)
	typeText(t, m, "acme")
	enter(t, m)
	typeText(t, m, "https://example.test/v1")
	enter(t, m)
	enter(t, m)
	typeText(t, m, key)
}

func TestProbeUsesTheAppsResolvedKeyAndStillSavesTheReference(t *testing.T) {
	t.Setenv("ONBOARDING_MISSING_KEY", "")
	existing := config.File{
		Model: "p/m",
		Providers: map[string]config.Provider{
			"p": {
				API: config.APICompletions, BaseURL: "https://example.test/v1",
				APIKey: "$ONBOARDING_MISSING_KEY", Models: []config.Model{{ID: "m"}},
			},
		},
	}
	var gotKey string
	m := onboarding.New(onboarding.Options{
		Path: filepath.Join(t.TempDir(), "settings.json"), File: existing, Key: "resolved-key",
		Probe: func(_ context.Context, _ config.Provider, key string) ([]string, error) {
			gotKey = key
			return []string{"m"}, nil
		},
	})
	for range 6 { // intro, provider, base URL, API, key, models -> validate
		enter(t, m)
	}
	require.Equal(t, "resolved-key", gotKey)
	require.Contains(t, view(m, 80), "✓ connected")
	enter(t, m) // review
	events := ctrlS(t, m)
	require.Len(t, events, 1)
	file, ok := events[0].Data.(config.File)
	require.True(t, ok)
	require.Equal(t, "$ONBOARDING_MISSING_KEY", file.Providers["p"].APIKey)
}
