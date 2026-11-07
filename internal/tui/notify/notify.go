package notify

import (
	"context"
	"os/exec"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	DefaultMinInterval = 3 * time.Second
	MaxTextLength = 200
	DefaultCommand = "notify-send"
)

const desktopTimeout = 2 * time.Second

type Kind int

const (
	Done Kind = iota
	Failed
	Input
)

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

type Config struct {
	Enabled bool
	Bell bool
	OSC bool
	Desktop bool
	Command string
	MinInterval time.Duration
	Now func() time.Time
}

func DefaultConfig() Config {
	return Config{
		Enabled:     true,
		Bell:        true,
		OSC:         true,
		MinInterval: DefaultMinInterval,
	}
}

type Notice struct {
	Kind  Kind
	Title string
	Body  string
	Agent string
}

type Notifier struct {
	mu   sync.Mutex
	cfg  Config
	last map[Kind]time.Time
}

func New(cfg Config) *Notifier {
	n := &Notifier{}
	n.SetConfig(cfg)
	return n
}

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

func (n *Notifier) Enabled() bool {
	if n == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Enabled
}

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

func sequence(cfg Config, title, body string) string {
	if !cfg.Bell && !cfg.OSC {
		return ""
	}

	var b []byte
	if cfg.Bell {
		b = append(b, '\a')
	}
	if cfg.OSC {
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

func desktopCommand(command, title, body string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), desktopTimeout)
		defer cancel()
		_ = exec.CommandContext(ctx, command, "--", title, body).Run()
		return nil
	}
}
