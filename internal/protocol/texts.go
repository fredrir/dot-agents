package protocol

// Model-facing text below is copied verbatim from DeepSeek Harness (MIT, see NOTICE).

const (
	subagentFreshDescription = "Delegate a self-contained task to a subagent (a separate agent that works in its own context) " +
		"to offload focused, independent work — research, a scoped " +
		"implementation, an analysis — so it does not consume this conversation's context. The subagent " +
		"returns its result, not its intermediate steps."
	subagentFreshPrompt = "The complete, self-contained task for the subagent. It does not share this " +
		"conversation's context, so include everything it needs."

	subagentForkDescription = "Delegate a task to a subagent that inherits this conversation: a child agent seeded with all " +
		"completed turns so far (it does not see the current in-flight turn). Use this when the subtask " +
		"builds on this conversation's context — a follow-up analysis, " +
		"a review, a continuation — without consuming this conversation's context for the work itself. " +
		"You receive its result, not its intermediate steps."
	subagentForkPrompt = "The task for the subagent. It already sees this conversation's completed turns, so build on them " +
		"freely and state only what is new."

	subagentLifecycleSuffix = " This tool starts an independently managed subagent and immediately returns its name. " +
		"If you are still online when it finishes, the runtime automatically delivers its completion notice. " +
		"The notice includes the final answer unless the child sent you a message just before finishing." +
		" Use `send_message` to steer it while running or continue its conversation after it finishes."

	subagentCwd         = "Initial child working directory. Relative paths use your current directory; omitted inherits it. Later directory changes in either agent are independent."
	subagentLabel       = "A short (3-5 word) description of the delegated task, for display. Use the language of the user's current request."
	subagentName        = "Optional short name for the subagent, unique among the subagents you create: lower-case letters, digits, and hyphens, starting with a letter, at most 32 characters; lead is reserved for the root agent. Omitted names default to agent-1, agent-2, and so on."
	sendMessageText     = "Send a message to an agent. A working agent receives it at its next step; an idle agent starts a new turn with it. Returns delivery confirmation."
	sendMessageAgent    = "The name of another agent in your subagent tree, as shown by list_agents."
	sendMessageBody     = "The message to deliver to the agent."
	waitAgentText       = "Wait for input at your next step, including agent messages, completion notifications, and user steering. Returns immediately if new input is pending. `timedOut: false` means new input is pending. Pending input is delivered to the model after code execution finishes."
	waitAgentTimeout    = "Wait duration in milliseconds, from 10000 through 3600000. Defaults to 30000."
	interruptAgentText  = "Ask a subagent to stop its current work. This call returns without waiting for it to stop. You can continue a local subagent's conversation later with send_message. External executions stop permanently and cannot receive follow-ups. Subagents it started will keep running."
	interruptAgentAgent = "The name of an agent created under you: your direct child or a deeper descendant."

	listAgentsText = "List your entire subagent tree: the root agent and all reachable continuable descendants, including yourself. " +
		"Rows carry names, descriptions, and status. A descendant's name is its path from the root, such as reviewer/checker. " +
		"You can message any other agent in the subagent tree. " +
		"running means it is working; inactive means no turn is executing; it does not indicate task completion, success, or failure. " +
		"corrupt, unsupported, or unavailable means this row's own descendants could not be read; the row itself is " +
		"still a member you can message. " +
		"While you remain active, you will be notified when a direct child finishes; there is no need to keep checking its status. " +
		"Use send_message to continue the conversation."

	taskCreateText      = "Create one unowned pending task on the shared Team task board."
	taskListText        = "List shared tasks, including readiness, owner, revision, blockers, and write-scope warnings."
	taskGetText         = "Read the complete latest value of one shared task before changing or executing it."
	taskUpdateText      = "Compare-and-set a shared task action using the latest revision from team_task_get or team_task_list."
	taskSubject         = "Concise task title."
	taskDescription     = "Complete task details and acceptance criteria."
	taskBlockedBy       = "Task ids that must complete first."
	taskWriteScopes     = "Advisory workspace-relative file or directory prefixes this task expects to modify."
	taskStatusFilter    = "Optional exact status filter."
	taskOwnerFilter     = "Optional owner agent name filter; cannot be combined with unowned."
	taskUnownedFilter   = "Filter tasks by whether they have no owner; cannot be combined with owner."
	taskReadyFilter     = "Optional readiness filter."
	taskCursor          = "Zero-based result offset. Defaults to 0."
	taskLimit           = "Number of rows, 1 through 100. Defaults to 50."
	taskID              = "Shared task id."
	taskExpected        = "Current task revision used as the CAS precondition."
	taskAction          = "Task transition to apply."
	taskEditSubject     = "Replacement title for edit."
	taskEditDescription = "Replacement details for edit."
	taskSetBlockedBy    = "Complete blocker list for set_dependencies."
	taskEditScopes      = "Replacement advisory write scopes for edit."
	taskOwner           = "Agent name of the root or any continuable descendant for root-only reassign; omit to unassign."

	teamPolicy = `A shared task board is available in this session. Task owners are agent names from list_agents. The root can reassign tasks to itself or any continuable descendant; other agents claim ready tasks themselves.

Split write work into disjoint scopes, record expected write scopes on shared tasks, and use task dependencies when work must be ordered. Write-scope overlap is advisory, not a lock.

Shared-task workflow is list, get, claim with the current revision, perform the work, then complete. Task readiness never starts an owner. The root agent must wait for required teammates before giving the final answer.

Task changes do not end wait_agent calls, add inbox messages, or start idle agents. Use send_message when another agent needs to act on a task.`

	delegationGuidanceFormat = "Start independent delegations with %s together in one assistant message and continue useful work while they run. " +
		"When only waiting for their results remains, end your turn instead of sleeping or polling; the next result starts a new turn. " +
		"Collect the subagent results required to complete the task before giving the user a final answer.\n\n" +
		"Agents may use different working directories; changes to shared files affect other agents. " +
		"Split parallel write work into disjoint file or directory scopes. " +
		"Bash, formatters, code generators, and scripts can overwrite concurrent edits without conflict detection; " +
		"coordinate their changes explicitly. The agent integrating the work must review the final diff and run relevant tests."

	rootIdentityFormat  = "You are the root agent. Your name is %q."
	childIdentityFormat = "You are a subagent delegated by agent %q.\nYour name is %q.\nThe root agent of your collaboration tree is %q."
	messagingGuidance   = "To message other agents, use send_message({ agent: \"<agent-name>\", message: \"...\" }).\n" +
		"Use list_agents({}) to find your collaborator agents and their names."
	depthLimitFormat = "Delegation depth for `%s`: current %d, maximum %d, remaining levels 0. Do not call `%s` at this depth; carry out the work directly."

	resultDeliveryGuidance = "Your final answer is delivered automatically if your " +
		"parent is still online. Include the result and relevant evidence in that answer; the parent does not " +
		"receive your full transcript, tool output, or reasoning. If your last action is a message to your " +
		"parent, the completion notice omits your final answer; include the result and relevant evidence in that message."

	agentMessagePrefixFormat = "Agent %s sent a message: "
	closingOmitted           = "It sent you a message just before finishing, so its closing message is omitted."
	closingMissing           = "It left no closing message."
	closingHeader            = "Its closing message:"
)

// Text below is dot-agents' own and kept factual.

const (
	answerDialogText      = "Answer a pending extension dialog. The agent whose extension opened it resumes with your answer. For select, value must be one of the options; for confirm, set confirmed; for input and editor, set value. Set cancel to dismiss it instead."
	answerDialogID        = "Dialog id from the dialog message."
	answerDialogValue     = "Chosen option for select, or the text for input and editor."
	answerDialogConfirmed = "Answer for confirm."
	answerDialogCancel    = "Dismiss the dialog without an answer."
	responderFormat       = "An extension in your session opened a %s dialog while your last tool call was running. That turn is paused until the dialog is answered. Answer it with answer_dialog using dialog_id %d. Only answer_dialog is available here; if you do not answer, the dialog goes to agent %q."
	escalatedFormat       = "An extension in agent %q opened a %s dialog that it did not answer. %q is paused until the dialog is answered. Answer it with answer_dialog using dialog_id %d."
	responderOnly         = "only answer_dialog is available while answering a dialog"
	pinText               = "Pin text to your context. Pinned text is re-inserted after every compaction of your context. Returns the pin id."
	pinBody               = "The exact text to keep."
	unpinText             = "Remove pinned text by its pin id."
	unpinID               = "Pin id returned by pin."
	restartedNotice       = "Your process was restarted after an interruption. Your previous turn did not finish."
	restartedWait         = "Your wait_agent call was interrupted by the restart."
	compactionFormat      = "Your context was compacted (%d tokens summarized). The full transcript is kept at %s."
	pinnedHeader          = "Pinned context:"
)
