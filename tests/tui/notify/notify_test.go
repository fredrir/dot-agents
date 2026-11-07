package notify_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/notify"
)

// clock returns a fake time source and a function that advances it.
func clock(t *testing.T) (func() time.Time, func(time.Duration)) {
	t.Helper()
	now := time.Unix(1_700_000_000, 0)
	return func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) }
}

// rawMessage executes cmd and returns the terminal payload it emits.
func rawMessage(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	require.NotNil(t, cmd, "command is nil")
	msg := cmd()
	raw, ok := msg.(tea.RawMsg)
	require.Truef(t, ok, "command returned %T, want tea.RawMsg", msg)
	text, ok := raw.Msg.(string)
	require.Truef(t, ok, "RawMsg payload is %T, want string", raw.Msg)
	return text
}

// desktopScript creates an executable that records its arguments in a file. NOTIFY_OUT is
// set for the test process, so the child inherits it; the live desktop is never touched.
func desktopScript(t *testing.T) (script, out string) {
	t.Helper()
	dir := t.TempDir()
	out = filepath.Join(dir, "args.txt")
	script = filepath.Join(dir, "notifier.sh")
	content := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$NOTIFY_OUT\"\n"
	require.NoError(t, os.WriteFile(script, []byte(content), 0o700))
	t.Setenv("NOTIFY_OUT", out)
	return script, out
}

func TestDisabledReturnsNilCommand(t *testing.T) {
	now, _ := clock(t)
	n := notify.New(notify.Config{
		Enabled: false,
		Bell:    true,
		OSC:     true,
		Desktop: true,
		Now:     now,
	})
	require.False(t, n.Enabled())
	require.Nil(t, n.Send(notify.Notice{Kind: notify.Done, Title: "work finished"}))

	// The zero value is disabled too.
	require.Nil(t, notify.New(notify.Config{}).Send(notify.Notice{Kind: notify.Input}))
	require.False(t, notify.New(notify.Config{}).Enabled())

	// A nil notifier is safe to call.
	var nilNotifier *notify.Notifier
	require.False(t, nilNotifier.Enabled())
	require.Nil(t, nilNotifier.Send(notify.Notice{Kind: notify.Failed}))
	nilNotifier.SetConfig(notify.Config{Enabled: true})
}

func TestEnabledWithoutChannelsReturnsNil(t *testing.T) {
	now, _ := clock(t)
	n := notify.New(notify.Config{Enabled: true, Now: now})
	require.True(t, n.Enabled())
	require.Nil(t, n.Send(notify.Notice{Kind: notify.Done, Title: "work finished", Body: "done"}))
}

func TestBellAndOSCPayload(t *testing.T) {
	now, _ := clock(t)
	n := notify.New(notify.Config{Enabled: true, Bell: true, OSC: true, Now: now})

	got := rawMessage(t, n.Send(notify.Notice{
		Kind:  notify.Done,
		Title: "work finished",
		Body:  "tests pass",
		Agent: "scout",
	}))

	want := "\a\x1b]9;work finished - scout: tests pass\x07"
	require.Equal(t, want, got)
}

func TestTerminalChannelsAreIndependent(t *testing.T) {
	now, _ := clock(t)

	bellOnly := notify.New(notify.Config{Enabled: true, Bell: true, Now: now})
	require.Equal(t, "\a", rawMessage(t, bellOnly.Send(notify.Notice{Kind: notify.Failed, Title: "work failed"})))

	oscOnly := notify.New(notify.Config{Enabled: true, OSC: true, Now: now})
	require.Equal(t,
		"\x1b]9;needs your input\x07",
		rawMessage(t, oscOnly.Send(notify.Notice{Kind: notify.Input})),
	)
}

func TestPayloadSanitizesControlCharacters(t *testing.T) {
	now, _ := clock(t)
	n := notify.New(notify.Config{Enabled: true, Bell: true, OSC: true, Now: now})

	got := rawMessage(t, n.Send(notify.Notice{
		Kind:  notify.Failed,
		Title: "bad\nthing\x1b]0;pwned\x07",
		Body:  "line1\r\nline2\t\u009b31m\x1b[0m",
		Agent: "sc\nout",
	}))

	// Newlines/tabs become spaces, ESC and C1 controls disappear, and nothing can break out
	// of the OSC payload.
	require.NotContains(t, got, "\n")
	require.NotContains(t, got, "\r")
	require.NotContains(t, got, "\u009b")
	require.Equal(t, 1, strings.Count(got, "\x1b"), "only the OSC 9 introducer may remain")
	require.Equal(t, 2, strings.Count(got, "\a"), "one bell plus the OSC terminator")

	want := "\a\x1b]9;bad thing]0;pwned - sc out: line1 line2 31m[0m\x07"
	require.Equal(t, want, got)
}

func TestSendDerivesTitleAndAgent(t *testing.T) {
	now, _ := clock(t)
	n := notify.New(notify.Config{Enabled: true, OSC: true, Now: now})

	got := rawMessage(t, n.Send(notify.Notice{
		Kind:  notify.Input,
		Body:  "approve the patch?",
		Agent: "reviewer",
	}))
	require.Contains(t, got, "\x1b]9;needs your input - reviewer: approve the patch?\x07")

	// An agent already present in the title is not added twice.
	got = rawMessage(t, n.Send(notify.Notice{
		Kind:  notify.Done,
		Title: "work finished - reviewer",
		Body:  "done",
		Agent: "reviewer",
	}))
	require.Contains(t, got, "work finished - reviewer: done")
	require.NotContains(t, got, "reviewer - reviewer")
}

func TestFormat(t *testing.T) {
	tests := []struct {
		name      string
		kind      notify.Kind
		agent     string
		message   string
		wantTitle string
		wantBody  string
	}{
		{name: "done with agent", kind: notify.Done, agent: "scout", message: "tests pass", wantTitle: "work finished - scout", wantBody: "tests pass"},
		{name: "failed without agent", kind: notify.Failed, message: "exit status 1", wantTitle: "work failed", wantBody: "exit status 1"},
		{name: "input with agent", kind: notify.Input, agent: "reviewer", message: "approve the patch?", wantTitle: "needs your input - reviewer", wantBody: "approve the patch?"},
		{name: "sanitized", kind: notify.Failed, agent: "sc\nout", message: "line1\nline2\x1b[0m", wantTitle: "work failed - sc out", wantBody: "line1 line2[0m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title, body := notify.Format(tt.kind, tt.agent, tt.message)
			require.Equal(t, tt.wantTitle, title)
			require.Equal(t, tt.wantBody, body)
		})
	}
}

func TestKindNames(t *testing.T) {
	require.Equal(t, "done", notify.Done.String())
	require.Equal(t, "failed", notify.Failed.String())
	require.Equal(t, "input", notify.Input.String())
	require.Equal(t, "unknown", notify.Kind(99).String())
}

func TestDefaultConfig(t *testing.T) {
	cfg := notify.DefaultConfig()
	require.True(t, cfg.Enabled)
	require.True(t, cfg.Bell)
	require.True(t, cfg.OSC)
	require.False(t, cfg.Desktop, "desktop notifications must be opt-in")
	require.Equal(t, notify.DefaultMinInterval, cfg.MinInterval)
	require.Nil(t, cfg.Now)
	require.Equal(t, "notify-send", notify.DefaultCommand)
}

func TestRateLimitPerKind(t *testing.T) {
	now, advance := clock(t)
	n := notify.New(notify.Config{
		Enabled:     true,
		Bell:        true,
		MinInterval: 3 * time.Second,
		Now:         now,
	})
	done := notify.Notice{Kind: notify.Done, Title: "work finished", Body: "one"}

	require.NotNil(t, n.Send(done), "first notice")
	require.Nil(t, n.Send(done), "duplicate inside the window")

	advance(2 * time.Second)
	require.Nil(t, n.Send(done), "still inside the window")

	// Another kind has its own window.
	require.NotNil(t, n.Send(notify.Notice{Kind: notify.Failed, Title: "work failed"}))

	advance(time.Second) // exactly 3s after the first done
	require.NotNil(t, n.Send(done), "window elapsed")
	require.Nil(t, n.Send(notify.Notice{Kind: notify.Failed, Title: "work failed"}), "failed is still limited")
}

func TestRateLimitDefaultInterval(t *testing.T) {
	now, advance := clock(t)
	n := notify.New(notify.Config{Enabled: true, Bell: true, Now: now})
	notice := notify.Notice{Kind: notify.Input, Title: "needs your input"}

	require.NotNil(t, n.Send(notice))
	advance(notify.DefaultMinInterval - time.Millisecond)
	require.Nil(t, n.Send(notice))
	advance(time.Millisecond)
	require.NotNil(t, n.Send(notice))
}

func TestSetConfigResetsRateLimitAndEnabled(t *testing.T) {
	now, advance := clock(t)
	cfg := notify.Config{Enabled: true, Bell: true, MinInterval: 10 * time.Second, Now: now}
	n := notify.New(cfg)
	notice := notify.Notice{Kind: notify.Done, Title: "work finished"}

	require.NotNil(t, n.Send(notice))
	advance(time.Second)
	require.Nil(t, n.Send(notice))

	// A config update (for example, the user toggled notifications) starts a new window.
	n.SetConfig(cfg)
	require.NotNil(t, n.Send(notice))

	cfg.Enabled = false
	n.SetConfig(cfg)
	require.False(t, n.Enabled())
	require.Nil(t, n.Send(notice))

	cfg.Enabled = true
	n.SetConfig(cfg)
	require.True(t, n.Enabled())
}

func TestDesktopCommandInvocation(t *testing.T) {
	script, out := desktopScript(t)
	now, _ := clock(t)
	n := notify.New(notify.Config{
		Enabled: true,
		Desktop: true,
		Command: script,
		Now:     now,
	})

	cmd := n.Send(notify.Notice{Kind: notify.Failed, Title: "work failed - scout", Body: "tests failed", Agent: "scout"})
	require.NotNil(t, cmd)

	// Send itself must not start anything; Bubble Tea runs the command.
	time.Sleep(50 * time.Millisecond)
	_, err := os.Stat(out)
	require.ErrorIs(t, err, fs.ErrNotExist)

	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			sub()
		}
	}

	data, err := os.ReadFile(out)
	require.NoError(t, err)
	require.Equal(t, "--\nwork failed - scout\ntests failed\n", string(data), "arguments end option parsing")
}

func TestDesktopCommandSeparatesOptionLikeTitle(t *testing.T) {
	script, out := desktopScript(t)
	now, _ := clock(t)
	n := notify.New(notify.Config{
		Enabled: true,
		Desktop: true,
		Command: script,
		Now:     now,
	})

	cmd := n.Send(notify.Notice{Kind: notify.Done, Title: "--icon=/tmp/pwn", Body: "-1"})
	require.NotNil(t, cmd)
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			sub()
		}
	}

	data, err := os.ReadFile(out)
	require.NoError(t, err)
	require.Equal(t, "--\n--icon=/tmp/pwn\n-1\n", string(data))
}

func TestDesktopDisabledDoesNotRunCommand(t *testing.T) {
	script, out := desktopScript(t)
	now, _ := clock(t)
	n := notify.New(notify.Config{
		Enabled: true,
		Bell:    true,
		OSC:     true,
		Desktop: false,
		Command: script,
		Now:     now,
	})

	rawMessage(t, n.Send(notify.Notice{Kind: notify.Done, Title: "work finished", Body: "done"}))
	_, err := os.Stat(out)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestDesktopCommandTimesOut(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the desktop timeout")
	}

	dir := t.TempDir()
	script := filepath.Join(dir, "slow.sh")
	// exec so the context kills the sleeping process itself instead of leaving an orphan.
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700))

	now, _ := clock(t)
	n := notify.New(notify.Config{Enabled: true, Desktop: true, Command: script, Now: now})
	cmd := n.Send(notify.Notice{Kind: notify.Done, Title: "work finished"})
	require.NotNil(t, cmd)

	start := time.Now()
	msg := cmd()
	require.Nil(t, msg)
	elapsed := time.Since(start)
	require.GreaterOrEqual(t, elapsed, time.Second, "the notifier should have been killed, not finished")
	require.Less(t, elapsed, 10*time.Second, "the notifier should be bounded by the 2s timeout")
}

func TestTruncatesToMaxTextLength(t *testing.T) {
	now, _ := clock(t)
	n := notify.New(notify.Config{Enabled: true, OSC: true, Now: now})
	long := strings.Repeat("é", 300)

	got := rawMessage(t, n.Send(notify.Notice{Kind: notify.Done, Title: long, Body: long}))
	require.True(t, utf8.ValidString(got), "truncation must not split a rune")

	const prefix = "\x1b]9;"
	start := strings.Index(got, prefix)
	require.NotEqual(t, -1, start)
	start += len(prefix)
	end := strings.IndexByte(got[start:], '\a')
	require.NotEqual(t, -1, end)
	fields := strings.SplitN(got[start:start+end], ": ", 2)
	require.Len(t, fields, 2)
	require.Equal(t, notify.MaxTextLength, utf8.RuneCountInString(fields[0]))
	require.Equal(t, notify.MaxTextLength, utf8.RuneCountInString(fields[1]))
	require.NotContains(t, got, "\x1b]777;", "only one OSC channel is emitted")
}
