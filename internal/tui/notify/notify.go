// Package notify tells the user when agent work finishes, fails, or needs input.
//
// A [Notifier] turns a [Notice] into a [tea.Cmd] that Bubble Tea runs off the UI goroutine:
// terminal escape sequences are delivered as [tea.RawMsg] values and desktop notifications
// run through an external command. Send must be called from Update (or an equivalent
// goroutine), never from View/Render, and the returned command must be handed back to
// Bubble Tea. The package itself never writes to the terminal.
//
// # Channels
//
// Bell writes a single BEL byte. OSC writes one OSC 9 payload ("title: body"), which iTerm2,
// WezTerm, Windows Terminal and other terminals understand. Only one OSC channel is used:
// emitting OSC 9 and OSC 777 together makes terminals that support both show the
// notification twice. Desktop runs [Config.Command] (default
// [DefaultCommand], "notify-send") with "--", the title and the body as its
// arguments; the separator stops a title that starts with a dash from being
// parsed as an option. The desktop process is bounded to two seconds and runs
// inside the command's goroutine, so it never blocks Update or rendering.
// Desktop defaults to false; the app turns it on from preferences so a fresh
// install never touches the user's desktop.
//
// # Platforms
//
// Bell and OSC work in Windows Terminal and Windows console hosts; OSC 9 is the
// Windows Terminal notification path. Desktop does not work out of the box on
// Windows: [DefaultCommand] is "notify-send", which only exists on Linux. The
// app leaves Desktop off, so Windows relies on the terminal channels; a user
// who enables it must set [Config.Command] to an installed notifier with a
// notify-send compatible command line (for example a PowerShell toast script).
//
// # Rate limiting
//
// Notices of the same [Kind] are rate limited: a second one within [Config.MinInterval]
// (default [DefaultMinInterval]) is dropped and Send returns nil. Different kinds have
// independent windows, so a failure right after a completion is still delivered. Notices
// are not queued or retried; a suppressed notice is discarded. [Notifier.SetConfig] resets
// the rate-limit history.
//
// # Sanitizing
//
// Titles and bodies are stripped of control characters (ESC, BEL, newlines, other C0/C1
// controls and Unicode format controls), whitespace is collapsed into single spaces, and
// each field is truncated to [MaxTextLength] runes. Untrusted agent names and messages
// therefore cannot inject terminal escapes or break the OSC framing.
package notify

import (
	"context"
	"os/exec"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	// DefaultMinInterval is the per-kind rate limit used when Config.MinInterval is zero.
	DefaultMinInterval = 3 * time.Second
	// MaxTextLength is the maximum number of runes kept in a title or body.
	MaxTextLength = 200
	// DefaultCommand is the desktop notifier used when Config.Command is empty.
	DefaultCommand = "notify-send"
)

// desktopTimeout bounds one desktop notifier invocation.
const desktopTimeout = 2 * time.Second

// Kind classifies why a notification is sent.
type Kind int

const (
	// Done means the agent finished its work.
	Done Kind = iota
	// Failed means the agent stopped with an error.
	Failed
	// Input means the agent is waiting for the user.
	Input
)

// String returns the short lower-case name of the kind.
func (k Kind) String() string {
	switch k {
	case Done:
		return "done"
	case Failed:
		return "failed"
	case Input:
		return "input"
	default:
		return "unknown"
	}
}

// Config controls a Notifier. The zero value is disabled and does nothing, which makes
// constructing a Notifier without user opt-in safe.
type Config struct {
	// Enabled turns the notifier on. When false, Send always returns nil.
	Enabled bool
	// Bell writes a BEL byte to the terminal.
	Bell bool
	// OSC writes one OSC 9 desktop-notification escape sequence. Terminals that do not
	// understand OSC 9 ignore it; no other OSC channel is written.
	OSC bool
	// Desktop runs Command for a native desktop notification.
	Desktop bool
	// Command is the desktop notifier executable. Empty means DefaultCommand. The title and
	// body are passed after a "--" separator, so a title that starts with a dash cannot be
	// interpreted as a notifier option. Use a wrapper script if extra flags are needed.
	Command string
	// MinInterval is the per-kind rate limit. Zero or negative means DefaultMinInterval.
	MinInterval time.Duration
	// Now supplies the clock for rate limiting. Nil means time.Now.
	Now func() time.Time
}

// DefaultConfig returns a conservative configuration: terminal bell and OSC notifications
// on, desktop notifications off, and the default rate limit. The app should copy this and
// set Enabled from the user's notification preference.
func DefaultConfig() Config {
	return Config{
		Enabled:     true,
		Bell:        true,
		OSC:         true,
		MinInterval: DefaultMinInterval,
	}
}

// Notice is one user-facing notification.
//
// Title may be empty; Send then uses the headline for Kind (see [Format]). Body is the
// detail line. Agent, when non-empty, is added to the title if neither the title nor the
// body already mentions it.
type Notice struct {
	Kind  Kind
	Title string
	Body  string
	Agent string
}

// Notifier rate limits notices and turns them into Bubble Tea commands. It is safe for
// concurrent use. The zero value is a disabled notifier.
type Notifier struct {
	mu   sync.Mutex
	cfg  Config
	last map[Kind]time.Time
}

// New returns a notifier with cfg. The config is normalized: MinInterval gets its default,
// Now becomes time.Now, and Command becomes DefaultCommand when empty. The rate-limit
// history starts empty.
func New(cfg Config) *Notifier {
	n := &Notifier{}
	n.SetConfig(cfg)
	return n
}

// SetConfig replaces the configuration and resets the rate-limit history. A nil notifier
// ignores the call.
func (n *Notifier) SetConfig(cfg Config) {
	if n == nil {
		return
	}
	if cfg.MinInterval <= 0 {
		cfg.MinInterval = DefaultMinInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Command == "" {
		cfg.Command = DefaultCommand
	}

	n.mu.Lock()
	n.cfg = cfg
	n.last = make(map[Kind]time.Time, 3)
	n.mu.Unlock()
}

// Enabled reports whether Send can produce a notification. A nil notifier is disabled.
func (n *Notifier) Enabled() bool {
	if n == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Enabled
}

// Send returns a command that emits the terminal escape sequences for notice and, when
// desktop notifications are enabled, starts the external notifier. It returns nil when the
// notifier is disabled, no channel is enabled, or a notice of the same kind was sent less
// than MinInterval ago. Send has no side effects of its own; everything happens when
// Bubble Tea executes the returned command.
func (n *Notifier) Send(notice Notice) tea.Cmd {
	if n == nil {
		return nil
	}

	title := sanitize(notice.Title)
	if title == "" {
		title = headline(notice.Kind)
	}
	body := sanitize(notice.Body)
	if agent := sanitize(notice.Agent); agent != "" && !mentions(title, agent) && !mentions(body, agent) {
		title = truncate(title+" - "+agent, MaxTextLength)
	}

	n.mu.Lock()
	cfg := n.cfg
	if !cfg.Enabled || (!cfg.Bell && !cfg.OSC && !cfg.Desktop) {
		n.mu.Unlock()
		return nil
	}
	now := cfg.Now()
	if last, seen := n.last[notice.Kind]; seen && now.Sub(last) < cfg.MinInterval {
		n.mu.Unlock()
		return nil
	}
	n.last[notice.Kind] = now
	n.mu.Unlock()

	var cmds []tea.Cmd
	if payload := sequence(cfg, title, body); payload != "" {
		cmds = append(cmds, tea.Raw(payload))
	}
	if cfg.Desktop {
		cmds = append(cmds, desktopCommand(cfg.Command, title, body))
	}
	return tea.Batch(cmds...)
}

// sequence builds the terminal payload for the enabled terminal channels. It returns an
// empty string when both Bell and OSC are off.
func sequence(cfg Config, title, body string) string {
	if !cfg.Bell && !cfg.OSC {
		return ""
	}

	var b []byte
	if cfg.Bell {
		b = append(b, '\a')
	}
	if cfg.OSC {
		// OSC 9: iTerm2, WezTerm, Windows Terminal and others. A single channel avoids
		// duplicate desktop notifications on terminals that understand several.
		b = append(b, "\x1b]9;"...)
		b = append(b, title...)
		if body != "" {
			b = append(b, ": "...)
			b = append(b, body...)
		}
		b = append(b, '\a')
	}
	return string(b)
}

// desktopCommand returns a command that runs one desktop notification. Bubble Tea executes
// commands in their own goroutine, so the UI stays responsive; the context kills a stuck
// notifier after desktopTimeout.
func desktopCommand(command, title, body string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), desktopTimeout)
		defer cancel()
		// The notification is best effort: a missing or failing notifier must never affect
		// the session. "--" ends option parsing so an agent-controlled title such as
		// "--icon=/tmp/x" cannot become a notify-send option.
		_ = exec.CommandContext(ctx, command, "--", title, body).Run()
		return nil
	}
}
