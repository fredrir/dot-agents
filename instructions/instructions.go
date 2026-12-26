// Package instructions holds what dot-agents says to a model.
package instructions

import "fmt"

const (
	Subagent       = "Start a worker on its own task and return at once. Its answer arrives as a message when it finishes."
	SubagentName   = "Unique short name for the worker, without spaces or slashes."
	SubagentPrompt = "The full task. The worker sees nothing else of this conversation."
	SubagentCwd    = "Working directory. Default: yours."

	SubagentFork       = "Start a worker that begins with a copy of this conversation. Otherwise the same as subagent."
	SubagentForkPrompt = "The task."

	SendMessage      = "Send a message to another agent. A working agent sees it at its next step, an idle one starts working on it."
	SendMessageAgent = "Name from list_agents, or lead."
	SendMessageText  = "The message."

	WaitAgent        = "Wait for the next message or answer and return it. Returns early if the user writes or nobody else is working."
	WaitAgentTimeout = "Longest wait in seconds. 0 only checks. Default: no limit."

	ListAgents = "List all workers and their status."

	InterruptAgent     = "Stop a worker you started, and the workers it started. Send it a message to continue."
	InterruptAgentName = "Name from list_agents."

	NothingInTime = "Nothing arrived in time."
	NobodyWorking = "Nobody else is working."
)

func Task(name, parent, prompt string) string {
	return fmt.Sprintf("You are %q, a worker started by %q. Your last message is sent to %q as your answer.\n\n%s", name, parent, parent, prompt)
}

func ForkTask(name, parent, prompt string) string {
	return fmt.Sprintf("You are now %q, a worker started by %q with a copy of its conversation. Your last message is sent to %q as your answer.\n\n%s", name, parent, parent, prompt)
}

func Message(from, text string) string { return fmt.Sprintf("Message from %s:\n\n%s", from, text) }

func Finished(name, answer string) string {
	if answer == "" {
		return name + " finished without an answer."
	}
	return fmt.Sprintf("%s finished:\n\n%s", name, answer)
}

func Incomplete(name, answer string) string {
	return withOutput(name+" reached its output token limit, so its answer is incomplete.", answer)
}

func Interrupted(name, output string) string {
	return withOutput(name+" was interrupted.", output)
}

func NotRun(name string) string {
	return name + " did not run: another extension in its pi took the message."
}

func Failed(name, reason, output string) string {
	return withOutput(fmt.Sprintf("%s failed: %s", name, reason), output)
}

func withOutput(text, output string) string {
	if output == "" {
		return text
	}
	return text + " Its last output:\n\n" + output
}

// Shortened introduces an answer that was cut. Cut marks each gap in it.
func Shortened(lines, bytes int, path string) string {
	return fmt.Sprintf("[Shortened: this answer has %d lines (%d KB). You see its start, its end and excerpts from the middle. Full answer: %s]", lines, (bytes+1023)/1024, path)
}

func Cut(first, last int) string {
	if first == last {
		return fmt.Sprintf("[... part of line %d cut ...]", first)
	}
	return fmt.Sprintf("[... lines %d-%d cut ...]", first, last)
}
