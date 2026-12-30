package mcp

import (
	"context"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/kernel"
)

const settle = time.Second

// Channel tells Claude Code when its workers sent something that no task delivers. The text stays for wait_agent.
func Channel(unread func(since time.Time) []kernel.Message, in io.Reader, out io.Writer) error {
	s := &server{out: out, calls: map[string]context.CancelFunc{}}
	s.handle = func(_ context.Context, req request) error {
		switch req.Method {
		case "initialize":
			go s.nudge(unread)
			return s.initialize(req, object{"experimental": object{"claude/channel": object{}}}, instructions.Channel)
		case "ping":
			return s.reply(req, object{})
		default: // Also server/discover: Claude Code takes channel messages only after the older handshake.
			return s.fail(req, methodNotFound, "Method not found: "+req.Method, nil)
		}
	}
	return s.read(in)
}

func (s *server) nudge(unread func(since time.Time) []kernel.Message) {
	last := time.Now()
	for range time.Tick(settle) {
		var names []string
		newest, due := last, false
		for _, message := range unread(last.Add(-settle)) {
			if message.Quiet || !message.Sent.After(last) {
				continue
			}
			names = append(names, message.From)
			due = due || time.Since(message.Sent) > settle // A wait_agent that is running takes it before that.
			if message.Sent.After(newest) {
				newest = message.Sent
			}
		}
		if !due {
			continue
		}
		last = newest
		slices.Sort(names)
		_ = s.write(object{"method": "notifications/claude/channel", "params": object{
			"content": instructions.Fill(instructions.Unread, "names", strings.Join(slices.Compact(names), ", ")),
		}})
	}
}
