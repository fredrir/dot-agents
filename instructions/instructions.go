package instructions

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

	Task     = `You are "{name}", a worker started by "{parent}". Your last message is sent to "{parent}" as your answer.`
	ForkTask = `You are now "{name}", a worker started by "{parent}" with a copy of its conversation. Your last message is sent to "{parent}" as your answer.`
	Message  = "Message from {name}:"

	Finished      = "{name} finished:"
	FinishedEmpty = "{name} finished without an answer."
	Incomplete    = "{name} reached its output token limit, so its answer is incomplete."
	Interrupted   = "{name} was interrupted."
	NotRun        = "{name} did not run: another extension in its pi took the message."
	Failed        = "{name} failed: {reason}"
	LastOutput    = "Its last output:"

	Shortened = "[Shortened: this answer has {lines} lines ({size} KB). You see its start, its end and excerpts from the middle. Full answer: {path}]"
	CutLines  = "[... lines {first}-{last} cut ...]"
	CutPart   = "[... part of line {line} cut ...]"
)
