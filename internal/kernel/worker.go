package kernel

import (
	"os"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/pi"
	"github.com/fredrir/dot-agents/internal/text"
)

const interruptGrace = 5 * time.Second

type worker struct {
	*Kernel
	agent *agent

	proc   *pi.Process
	events <-chan pi.Event
	prompts int
	running bool
	aborted bool
	output  output
	deadline <-chan time.Time
	idle     <-chan time.Time
}

func (k *Kernel) live(a *agent) {
	w := &worker{Kernel: k, agent: a}
	for {
		changed, more := w.next()
		if !more {
			return
		}
		select {
		case <-w.ctx.Done():
		case <-changed:
		case event := <-w.events:
			w.handle(event)
		case <-w.deadline:
			w.stop()
			w.finish(w.report(instructions.Interrupted, w.shorten(a, w.output.text())))
		case <-w.idle:
			w.stop()
		}
	}
}

func (w *worker) next() (<-chan struct{}, bool) {
	a := w.agent
	for {
		w.mu.Lock()
		busy, changed := w.running || w.prompts > 0, w.changed
		switch {
		case w.ctx.Err() != nil:
			w.releaseSlot(a)
			w.mu.Unlock()
			w.stop()
			return nil, false

		case a.interrupted && !busy:
			w.mu.Unlock()
			w.finish(w.report(instructions.Interrupted, ""))

		case a.interrupted:
			w.mu.Unlock()
			if w.deadline == nil {
				w.deadline = time.After(interruptGrace)
			}
			if !w.aborted && w.prompts == 0 {
				w.aborted = true
				w.proc.Abort()
			}
			return changed, true

		case a.ready() && !a.waiting:
			w.idle = nil
			w.requestSlot(a)
			if !a.hasSlot {
				if a.status != Queued {
					a.status = Queued
					w.signal()
				}
				w.mu.Unlock()
				return changed, true
			}
			a.status = Running
			prompt := a.takeInbox()
			w.signal()
			w.mu.Unlock()
			w.prompt(prompt)

		case busy:
			w.mu.Unlock()
			return changed, true

		default:
			w.releaseSlot(a)
			a.alive = w.proc != nil
			w.mu.Unlock()
			if w.proc == nil {
				return nil, false
			}
			if w.idle == nil {
				w.idle = time.After(time.Duration(w.opts.Config.IdleMinutes * float64(time.Minute)))
			}
			return changed, true
		}
	}
}

func (w *worker) prompt(text string) {
	if w.proc == nil {
		if err := w.start(); err != nil {
			w.finish(w.report(instructions.Failed, "", "reason", err.Error()))
			return
		}
	}
	w.proc.Prompt(text)
	w.prompts++
}

func (w *worker) start() error {
	if err := os.MkdirAll(w.opts.SessionDir, 0o700); err != nil {
		return err
	}
	a := w.agent
	proc, err := pi.Start(pi.Spec{
		Command: w.opts.Pi, Cwd: a.cwd, SessionDir: w.opts.SessionDir, SessionFile: a.sessionFile, Name: a.name,
		Model: a.model, Thinking: a.thinking,
		Env: []string{EnvSocket + "=" + w.opts.Socket, EnvAgent + "=" + a.id},
	})
	if err != nil {
		return err
	}
	w.proc, w.events = proc, proc.Events()
	return nil
}

func (w *worker) stop() {
	if w.proc != nil {
		w.proc.Stop()
	}
	w.proc, w.events, w.idle = nil, nil, nil
	w.prompts, w.running = 0, false
}

func (w *worker) handle(event pi.Event) {
	a := w.agent
	switch event := event.(type) {
	case pi.SessionFile:
		w.update(func() { a.sessionFile = event.Path })
	case pi.PromptAccepted:
		w.prompts--
		switch event.Disposition {
		case "started":
			w.begin()
		case "handled":
			if !w.running {
				w.finish(w.report(instructions.NotRun, ""))
			}
		}
	case pi.PromptRejected:
		w.prompts--
		if report := w.report(instructions.Failed, "", "reason", event.Reason); w.running {
			w.update(func() { w.deliver(a.parent, report) })
		} else {
			w.finish(report)
		}
	case pi.QueueCleared:
		w.update(func() { a.inbox = append(event.Prompts, a.inbox...) })
	case pi.Started:
		w.begin()
	case pi.ToolStarted:
		w.update(func() { a.tool = event.Name })
	case pi.ToolEnded:
		w.update(func() { a.tool = "" })
	case pi.Reply:
		w.output.add(event)
		w.update(func() {
			a.turns++
			a.input += event.InputTokens
			a.output += event.OutputTokens
		})
	case pi.Settled:
		w.running = false
		w.finish(w.outcome(event.Aborted))
	case pi.Exited:
		busy := w.running || w.prompts > 0
		w.stop()
		if busy {
			w.finish(w.report(instructions.Failed, w.shorten(a, w.output.text()), "reason", event.Reason))
		}
	}
}

func (w *worker) begin() {
	w.running = true
	w.idle = nil
	w.update(func() {
		w.takeSlot(w.agent)
		w.agent.status = Running
	})
}

func (w *worker) finish(report string) {
	w.output = output{}
	w.update(func() {
		a := w.agent
		if w.prompts == 0 {
			a.interrupted = false
			w.aborted, w.deadline = false, nil
		}
		a.status, a.tool = Idle, ""
		w.deliver(a.parent, report)
	})
}

func (w *worker) outcome(aborted bool) string {
	last := w.output.last
	text := w.shorten(w.agent, w.output.text())
	switch {
	case aborted:
		return w.report(instructions.Interrupted, text)
	case last.StopReason == "error":
		return w.report(instructions.Failed, text, "reason", last.Error)
	case last.StopReason == "length":
		return w.report(instructions.Incomplete, text)
	case text == "":
		return w.report(instructions.FinishedEmpty, "")
	default:
		return w.report(instructions.Finished, "") + "\n\n" + text
	}
}

func (w *worker) report(text, output string, values ...any) string {
	report := instructions.Fill(text, append(values, "name", w.agent.name)...)
	if output == "" {
		return report
	}
	return report + " " + instructions.LastOutput + "\n\n" + output
}

type output struct {
	answers []string
	partial string
	last    pi.Reply
}

func (o *output) add(reply pi.Reply) {
	o.last = reply
	switch text := strings.TrimSpace(reply.Text); {
	case text == "":
	case reply.StopReason == "stop":
		o.answers = append(o.answers, text)
		o.partial = ""
	default:
		o.partial = text
	}
}

func (o *output) text() string {
	parts := o.answers
	if o.partial != "" {
		parts = append(parts, o.partial)
	}
	return strings.Join(parts, "\n\n")
}

func (k *Kernel) shorten(a *agent, answer string) string {
	answer = text.Clean(answer)
	limit := k.opts.Config.AnswerLimit
	if len(answer) <= limit {
		return answer
	}
	path, err := k.saveAnswer(a, answer)
	if err != nil {
		return answer
	}
	notice := instructions.Fill(instructions.Shortened,
		"lines", strings.Count(answer, "\n")+1, "size", (len(answer)+1023)/1024, "path", path)
	return notice + "\n\n" + text.Shorten(answer, limit)
}
