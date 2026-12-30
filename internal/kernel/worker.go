package kernel

import (
	"slices"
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

	proc     *pi.Process
	events   <-chan pi.Event
	prompts  int
	running  bool
	aborted  bool
	output   output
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
			w.finish(w.report(instructions.Interrupted, w.shorten(a, w.output.text())), true)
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
			w.finish(w.report(instructions.Interrupted, ""), true)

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
				if a.Status != Queued {
					a.enter(Queued)
					w.signal()
				}
				w.mu.Unlock()
				return changed, true
			}
			a.enter(Running)
			prompt := a.takeInbox()
			a.sent = append(a.sent, Message{Text: prompt})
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
			w.finish(w.report(instructions.Failed, "", "reason", err.Error()), true)
			return
		}
	}
	w.proc.Prompt(text)
	w.prompts++
}

func (w *worker) start() error {
	a := w.agent
	proc, err := pi.Start(pi.Spec{
		Command: w.opts.Pi, Cwd: a.Cwd, SessionDir: w.dir(a.Name), SessionFile: a.SessionFile, Name: a.Name,
		Model: a.Model, Thinking: a.Thinking,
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
		w.update(func() { a.SessionFile = event.Path })
	case pi.PromptAccepted:
		w.prompts--
		switch event.Disposition {
		case "started":
			w.begin()
		case "handled":
			if !w.running {
				w.finish(w.report(instructions.NotRun, ""), true)
			}
		}
	case pi.PromptRejected:
		w.prompts--
		if report := w.report(instructions.Failed, "", "reason", event.Reason); w.running {
			w.update(func() { w.deliver(a.parent, Message{From: a.Name, Text: report}) })
		} else {
			w.finish(report, true)
		}
	case pi.QueueCleared:
		w.update(func() {
			cleared := make([]Message, len(event.Prompts))
			for i, prompt := range event.Prompts {
				cleared[i].Text = prompt
			}
			a.Inbox, a.sent = slices.Concat(cleared, a.Inbox), nil
		})
	case pi.Received:
		w.update(func() { a.sent = a.sent[min(1, len(a.sent)):] })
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
			w.finish(w.report(instructions.Failed, w.shorten(a, w.output.text()), "reason", event.Reason), true)
		}
	}
}

func (w *worker) begin() {
	w.running = true
	w.idle = nil
	w.update(func() {
		w.takeSlot(w.agent)
		w.agent.enter(Running)
	})
}

func (w *worker) finish(report string, failed bool) {
	w.output = output{}
	w.update(func() {
		a := w.agent
		if w.prompts == 0 {
			a.interrupted = false
			w.aborted, w.deadline = false, nil
			a.sent = nil
		}
		a.tool = ""
		a.end(Idle, report, failed)
		w.deliver(a.parent, a.report())
	})
}

func (w *worker) outcome(aborted bool) (report string, failed bool) {
	last := w.output.last
	text := w.shorten(w.agent, w.output.text())
	switch {
	case aborted:
		return w.report(instructions.Interrupted, text), true
	case last.StopReason == "error":
		return w.report(instructions.Failed, text, "reason", last.Error), true
	case last.StopReason == "length":
		return w.report(instructions.Incomplete, text), true
	case text == "":
		return w.report(instructions.FinishedEmpty, ""), false
	default:
		return w.report(instructions.Finished, "") + "\n\n" + text, false
	}
}

func (w *worker) report(text, output string, values ...any) string {
	report := instructions.Fill(text, append(values, "name", w.agent.Name)...)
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
