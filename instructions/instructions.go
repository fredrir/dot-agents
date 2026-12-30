package instructions

const (
	Subagent         = "Start a worker on its own task and return at once. Its answer arrives as a message when it finishes."
	SubagentMCP      = "Start a worker on its own task and return at once. If the call becomes a background task, the answer is that task's result. If not, wait_agent returns it."
	SubagentName     = "Unique short name for the worker, without spaces or slashes."
	SubagentPrompt   = "The full task. The worker sees nothing else of this conversation."
	SubagentCwd      = "Working directory. Default: yours."
	SubagentModel    = "Model, provider/id or ID. Default: configured, or yours."
	SubagentThinking = "Thinking level: off, minimal, low, medium, high, xhigh, max. Default: configured, or yours."
	ModelsAvailable  = "Available: {models}."

	SubagentFork       = "Start a worker that begins with a copy of this conversation. Otherwise the same as subagent."
	SubagentForkPrompt = "The task."

	SendMessage      = "Send a message to another agent. A working agent sees it at its next step, any other continues its conversation with it."
	SendMessageMCP   = SendMessage + " The answer comes back as it does for subagent."
	SendMessageAgent = "Name from list_agents, lead, or the name of a worker from an earlier session in this directory."
	SendMessageText  = "The message."

	WaitAgent        = "Wait for the next message or answer and return it. Returns early if the user writes or nobody else is working."
	WaitAgentMCP     = "Wait for the next message or answer and return it. Returns early if nobody else is working. The answer of a background task arrives by itself, so do not wait for it."
	WaitAgentTimeout = "Longest wait in seconds. 0 only checks. Default: no limit."

	ListAgents = "List the workers of this session with their status, and the interrupted ones of other sessions in this directory."

	InterruptAgent     = "Stop a worker you started, and the workers it started. Send it a message to continue."
	InterruptAgentName = "Name from list_agents."

	MCP = "Workers are coding agents that run beside you in this project, each on its own task and with its own conversation. They stop when this session ends, but keep their conversation: send_message continues one by name."

	Channel = "Tells you when a worker of dot-agents sent you something that you have not read. The wait_agent tool of dot-agents returns it."
	Unread  = "Unread from {names}. wait_agent returns it."

	NothingInTime = "Nothing arrived in time."
	NobodyWorking = "Nobody else is working."

	Task     = `You are "{name}", a worker started by "{parent}". Your last message is sent to "{parent}" as your answer.`
	ForkTask = `You are now "{name}", a worker started by "{parent}" with a copy of its conversation. Your last message is sent to "{parent}" as your answer.`
	Message  = "Message from {name}:"

	Finished      = "{name} finished:"
	FinishedEmpty = "{name} finished without an answer."
	Incomplete    = "{name} reached its output token limit, so its answer is incomplete."
	Interrupted   = "{name} was interrupted."
	Stopped       = "{name} was interrupted when dot-agents stopped. Its conversation is saved, and a message continues it."
	Elsewhere     = "{name}: interrupted, from an earlier or another session"
	ModelNotAgent = "start one with subagent model {model}"
	NotRun        = "{name} did not run: another extension in its pi took the message."
	AlreadyRead   = "The answer of {name} was already delivered."
	Failed        = "{name} failed: {reason}"
	LastOutput    = "Its last output:"

	Shortened = "[Output exceeded size limit. Full output contained: {lines} lines ({size} KB). If needed, the full answer can be read here: {path}]"
	CutLines  = "[... lines {first}-{last} cut ...]"
	CutPart   = "[... part of line {line} cut ...]"
)
