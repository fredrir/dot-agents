package instructions

const (
	Subagent         = "Start a worker and return immediately. Its answer arrives as a message when done."
	SubagentMCP      = "Start a worker and return immediately. If a background task starts, its answer is the task result; otherwise call wait_agent."
	SubagentName     = "Unique short name (letters, digits, -, _)."
	SubagentPrompt   = "Self-contained task. The worker does not see this conversation."
	SubagentCwd      = "Working directory. Default: yours."
	SubagentModel    = "Model (provider/id or id). Default: configured or yours."
	SubagentThinking = "Thinking level: off, minimal, low, medium, high, xhigh, max. Default: configured or yours."
	ModelsAvailable  = "Available: {models}."

	SubagentFork       = "Start a worker with a copy of this conversation. Otherwise like subagent."
	SubagentForkPrompt = "The task."

	SendMessage      = "Message another agent. Working agents receive it at their next step; others resume their conversation."
	SendMessageMCP   = SendMessage + " Answers arrive as with subagent."
	SendMessageAgent = "Name from list_agents, lead, or a worker from an earlier session here."
	SendMessageText  = "The message."

	WaitAgent       = "Wait for the next message or answer, or until all specified agents finish. Returns early if a worker fails or messages you, the user writes, nobody else is working. Max wait duration: 1 hour (Wakes you up after 1 hour regardless of the wake condition being fulfilled or not, as a fallback)"
	WaitAgentMCP    = "Wait for the next message or answer, or until all specified agents finish. Returns early if a worker fails or messages you, nobody else is working. Max wait duration: 1 hour (Wakes you up after 1 hour regardless of the wake condition being fulfilled or not, as a fallback). Background task answers arrive automatically; do not wait for them."
	WaitAgentAgents = "Workers to wait for; other answers are held until all finish. Default: next message or answer."

	ListAgents = "List workers and their status, plus interrupted workers from other sessions here."

	InterruptAgent     = "Stop a worker you started and its child workers. Resume with send_message."
	InterruptAgentName = "Name from list_agents."

	MCP = "Workers are parallel coding agents in this project, each with its own conversation. They stop when this session ends, but keep their history; resume any by name with send_message."

	Channel = "Notifies you of unread messages from dot-agents workers. Call dot-agents wait_agent to read them."
	Unread  = "Unread from {names}. Call wait_agent."

	StillWorking  = "Still working after 1 hour: {names}."
	NotWorking    = "None of those workers are working."
	NobodyWorking = "No working agents."

	Task     = `You are "{name}", a worker started by "{parent}". Your final message is sent back as your answer.`
	ForkTask = `You are now "{name}", a worker forked from "{parent}". Your final message is sent back as your answer.`
	Message  = "Message from {name}:"

	Finished      = "{name} finished:"
	FinishedEmpty = "{name} finished with no answer."
	Incomplete    = "{name} hit its output token limit; answer incomplete."
	Interrupted   = "{name} was interrupted."
	Stopped       = "{name} was interrupted when dot-agents stopped. Conversation saved; resume with send_message."
	Elsewhere     = "{name}: interrupted (another session)"
	ModelNotAgent = `use subagent with model "{model}"`
	NotRun        = "{name} did not run: a pi extension handled the message."
	AlreadyRead   = "Answer from {name} was already delivered."
	Failed        = "{name} failed: {reason}"
	LastOutput    = "Last output:"

	Shortened = "[Output exceeded size limit ({lines} lines, {size} KB). Read the full answer if needed: {path}]"
	CutLines  = "[... lines {first}-{last} cut ...]"
	CutPart   = "[... part of line {line} cut ...]"
)
