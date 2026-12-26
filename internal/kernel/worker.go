package kernel

import (
	"context"
	"os"
	"strings"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/pi"
	"github.com/fredrir/dot-agents/internal/text"
)

// live works off a worker's inbox and ends when it is empty.
func (k *Kernel) live(a *agent) {
	for {
		k.mu.Lock()
		if len(a.inbox) == 0 || k.ctx.Err() != nil {
			a.alive = false
			k.mu.Unlock()
			return
		}
		ctx, cancel := context.WithCancel(k.ctx)
		a.cancel = cancel
		a.status = Queued
		k.mu.Unlock()
		k.work(ctx, a)
		cancel()
	}
}

// work runs one pi process until it has nothing left to do. A later message starts a new
// process, which continues the same pi session.
func (k *Kernel) work(ctx context.Context, a *agent) {
	if !k.acquireSlot(ctx, a) {
		k.report(a, instructions.Interrupted(a.name, ""))
		return
	}
	defer k.releaseSlot(a)

	if err := os.MkdirAll(k.opts.SessionDir, 0o700); err != nil {
		k.report(a, instructions.Failed(a.name, err.Error(), ""))
		return
	}
	proc, err := pi.Start(pi.Spec{
		Command: k.opts.Pi, Cwd: a.cwd,
		SessionDir: k.opts.SessionDir, SessionID: a.sessionID, SessionFile: a.sessionFile,
		Model: a.model, Thinking: a.thinking,
		Env: []string{EnvSocket + "=" + k.opts.Socket, EnvAgent + "=" + a.id},
	})
	if err != nil {
		k.report(a, instructions.Failed(a.name, err.Error(), ""))
		return
	}
	k.mu.Lock()
	a.proc = proc
	a.status = Running
	k.mu.Unlock()
	k.supervise(ctx, a, proc)

	k.mu.Lock()
	a.proc = nil
	a.tool = ""
	k.mu.Unlock()
	k.releaseSlot(a)
	proc.Stop()
}

// supervise feeds the inbox to a process and reports the outcome of each of its runs.
func (k *Kernel) supervise(ctx context.Context, a *agent, proc *pi.Process) {
	var last pi.Reply
	prompts, runs := 0, 0 // prompts without a response, and runs that have not settled
	for {
		if ctx.Err() != nil {
			k.report(a, instructions.Interrupted(a.name, ""))
			return
		}
		k.mu.Lock()
		if len(a.inbox) > 0 && !a.waiting {
			prompt := a.takeInbox()
			k.mu.Unlock()
			if !k.acquireSlot(ctx, a) {
				continue
			}
			proc.Prompt(prompt)
			prompts++
			continue
		}
		if prompts == 0 && runs == 0 {
			k.mu.Unlock()
			return
		}
		changed := a.changed
		k.mu.Unlock()

		var event pi.Event
		select {
		case <-ctx.Done():
			continue
		case <-changed:
			continue
		case event = <-proc.Events():
		}

		switch event := event.(type) {
		case pi.PromptAccepted:
			prompts--
			if event.Started {
				runs++
				k.update(func() { a.status = Running })
			}
		case pi.PromptRejected:
			prompts--
			k.report(a, instructions.Failed(a.name, event.Reason, ""))
		case pi.ToolStarted:
			k.update(func() { a.tool = event.Name })
		case pi.ToolEnded:
			k.update(func() { a.tool = "" })
		case pi.Reply:
			last = event
			k.update(func() {
				a.turns++
				a.input += event.InputTokens
				a.output += event.OutputTokens
			})
		case pi.Settled:
			runs = max(0, runs-1)
			k.report(a, k.outcome(a, last, event.Aborted))
			last = pi.Reply{}
		case pi.Exited:
			k.report(a, instructions.Failed(a.name, event.Reason, k.shorten(a, last.Text)))
			return
		}
	}
}

func (k *Kernel) outcome(a *agent, last pi.Reply, aborted bool) string {
	answer := k.shorten(a, last.Text)
	switch {
	case aborted:
		return instructions.Interrupted(a.name, answer)
	case last.StopReason == "error":
		return instructions.Failed(a.name, last.Error, answer)
	case last.StopReason == "length":
		return instructions.Incomplete(a.name, answer)
	default:
		return instructions.Finished(a.name, answer)
	}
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

// report tells a worker's parent how its work ended.
func (k *Kernel) report(a *agent, message string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	a.status = Idle
	k.deliver(a.parent, message)
}

func (k *Kernel) update(change func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	change()
	k.lead.signal()
}

// acquireSlot waits until the worker may call models. It does nothing if it already may.
func (k *Kernel) acquireSlot(ctx context.Context, a *agent) bool {
	k.mu.Lock()
	hasSlot := a.hasSlot
	k.mu.Unlock()
	if hasSlot {
		return true
	}
	select {
	case k.slots <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	a.hasSlot = true
	return true
}

func (k *Kernel) releaseSlot(a *agent) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if a.hasSlot {
		a.hasSlot = false
		<-k.slots
	}
}
