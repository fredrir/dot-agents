package kernel

import (
	"os"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/pi"
	"github.com/fredrir/dot-agents/internal/text"
)

// interruptGrace is how long pi gets to end a run before its process is stopped instead.
const interruptGrace = 5 * time.Second

// worker is what the goroutine that looks after an agent knows about its pi process.
type worker struct {
	*Kernel
	agent *agent

	proc   *pi.Process
	events <-chan pi.Event
	// prompts counts the prompts pi has not responded to. running is true during a run.
	prompts int
	running bool
	aborted bool
	output  output
	// deadline is set while an interrupt is pending, idle while there is nothing to do.
	deadline <-chan time.Time
	idle     <-chan time.Time
}

// live looks after a worker from its first message until its process is stopped. A later
// message starts it again, and pi continues the same session.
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
			w.finish(instructions.Interrupted(a.name, w.shorten(a, w.output.text())))
		case <-w.idle:
			w.stop()
		}
	}
}

// next does what can be done now. It returns a channel that closes when that may have changed,
// and whether there is anything left to wait for.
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

		case a.interrupted && !busy: // it was still queued
			w.mu.Unlock()
			w.finish(instructions.Interrupted(a.name, ""))

		case a.interrupted:
			w.mu.Unlock()
			if w.deadline == nil {
				w.deadline = time.After(interruptGrace)
			}
			// pi ignores an abort that comes before it has started the run.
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
			w.finish(instructions.Failed(w.agent.name, err.Error(), ""))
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
				w.finish(instructions.NotRun(a.name))
			}
		}
	case pi.PromptRejected:
		w.prompts--
		if report := instructions.Failed(a.name, event.Reason, ""); w.running {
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
			w.finish(instructions.Failed(a.name, event.Reason, w.shorten(a, w.output.text())))
		}
	}
}

// begin notes that pi works on a run, which one of its extensions may have started.
func (w *worker) begin() {
	w.running = true
	w.idle = nil
	w.update(func() {
		w.takeSlot(w.agent)
		w.agent.status = Running
	})
}

// finish tells the worker's parent how its work ended.
func (w *worker) finish(report string) {
	w.output = output{}
	w.update(func() {
		a := w.agent
		if w.prompts == 0 { // otherwise another run follows, and an interrupt is meant for it too
			a.interrupted = false
			w.aborted, w.deadline = false, nil
		}
		a.status, a.tool = Idle, ""
		w.deliver(a.parent, report)
	})
}

func (w *worker) outcome(aborted bool) string {
	name, last := w.agent.name, w.output.last
	text := w.shorten(w.agent, w.output.text())
	switch {
	case aborted:
		return instructions.Interrupted(name, text)
	case last.StopReason == "error":
		return instructions.Failed(name, last.Error, text)
	case last.StopReason == "length":
		return instructions.Incomplete(name, text)
	default:
		return instructions.Finished(name, text)
	}
}

// output collects what a run has to say. A message that arrives after the answer makes the
// model answer again, and then both answers count.
type output struct {
	answers []string
	// partial is the latest text that came with a tool call or before an error.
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
		return answer // cutting it would lose the rest
	}
	return instructions.Shortened(strings.Count(answer, "\n")+1, len(answer), path) + "\n\n" + text.Shorten(answer, limit)
}
