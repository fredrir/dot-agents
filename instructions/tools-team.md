<!-- key: tool.subagent.label -->
Subagent

<!-- key: tool.subagent.description -->
Delegate a self-contained task to a subagent (a separate agent that works in its own context) to offload focused, independent work research, a scoped implementation, an analysis so it does not consume this conversation's context. The subagent returns its result, not its intermediate steps. This tool starts an independently managed subagent and immediately returns its name. If you are still online when it finishes, the runtime automatically delivers its completion notice. The notice includes the final answer unless the child sent you a message just before finishing. Use `send_message` to steer it while running or continue its conversation after it finishes.

<!-- key: tool.subagent_fork.label -->
Subagent

<!-- key: tool.subagent_fork.description -->
Delegate a task to a subagent that inherits this conversation: a child agent seeded with all completed turns so far (it does not see the current in-flight turn). Use this when the subtask builds on this conversation's context a follow-up analysis, a review, a continuation without consuming this conversation's context for the work itself. You receive its result, not its intermediate steps. This tool starts an independently managed subagent and immediately returns its name. If you are still online when it finishes, the runtime automatically delivers its completion notice. The notice includes the final answer unless the child sent you a message just before finishing. Use `send_message` to steer it while running or continue its conversation after it finishes.

<!-- key: tool.subagent.arg.cwd -->
Initial child working directory. Relative paths use your current directory; omitted inherits it. Later directory changes in either agent are independent.

<!-- key: tool.subagent.arg.description -->
A short (3-5 word) description of the delegated task, for display. Use the language of the user's current request.

<!-- key: tool.subagent.arg.name -->
Optional short name for the subagent, unique among the subagents you create: lower-case letters, digits, and hyphens, starting with a letter, at most 32 characters; lead is reserved for the root agent. Omitted names default to agent-1, agent-2, and so on.

<!-- key: tool.subagent.arg.prompt -->
The complete, self-contained task for the subagent. It does not share this conversation's context, so include everything it needs.

<!-- key: tool.subagent_fork.arg.prompt -->
The task for the subagent. It already sees this conversation's completed turns, so build on them freely and state only what is new.

<!-- key: tool.send_message.label -->
Send message

<!-- key: tool.send_message.description -->
Send a message to an agent. A working agent receives it at its next step; an idle agent starts a new turn with it. Returns delivery confirmation.

<!-- key: tool.send_message.arg.agent -->
The name of another agent in your subagent tree, as shown by list_agents.

<!-- key: tool.send_message.arg.message -->
The message to deliver to the agent.

<!-- key: tool.wait_agent.label -->
Wait agent

<!-- key: tool.wait_agent.description -->
Wait for input at your next step, including agent messages, completion notifications, and user steering. Returns immediately if new input is pending. `timedOut: false` means new input is pending. Pending input is delivered to the model after code execution finishes.

<!-- key: tool.wait_agent.arg.timeout_ms -->
Wait duration in milliseconds, from 10000 through 3600000. Defaults to 30000.

<!-- key: tool.list_agents.label -->
List agents

<!-- key: tool.list_agents.description -->
List your entire subagent tree: the root agent and all reachable continuable descendants, including yourself. Rows carry names, descriptions, and status. A descendant's name is its path from the root, such as reviewer/checker. You can message any other agent in the subagent tree. running means it is working; inactive means no turn is executing; it does not indicate task completion, success, or failure. corrupt, unsupported, or unavailable means this row's own descendants could not be read; the row itself is still a member you can message. While you remain active, you will be notified when a direct child finishes; there is no need to keep checking its status. Use send_message to continue the conversation.

<!-- key: tool.interrupt_agent.label -->
Interrupt agent

<!-- key: tool.interrupt_agent.description -->
Ask a subagent to stop its current work. This call returns without waiting for it to stop. You can continue a local subagent's conversation later with send_message. External executions stop permanently and cannot receive follow-ups. Subagents it started will keep running.

<!-- key: tool.interrupt_agent.arg.agent -->
The name of an agent created under you: your direct child or a deeper descendant.

<!-- key: tool.team_task_create.label -->
Create task

<!-- key: tool.team_task_create.description -->
Create one unowned pending task on the shared Team task board.

<!-- key: tool.team_task_create.arg.subject -->
Concise task title.

<!-- key: tool.team_task_create.arg.description -->
Complete task details and acceptance criteria.

<!-- key: tool.team_task_create.arg.blocked_by -->
Task ids that must complete first.

<!-- key: tool.team_task_create.arg.write_scopes -->
Advisory workspace-relative file or directory prefixes this task expects to modify.

<!-- key: tool.team_task_list.label -->
List tasks

<!-- key: tool.team_task_list.description -->
List shared tasks, including readiness, owner, revision, blockers, and write-scope warnings.

<!-- key: tool.team_task_list.arg.status -->
Optional exact status filter.

<!-- key: tool.team_task_list.arg.owner -->
Optional owner agent name filter; cannot be combined with unowned.

<!-- key: tool.team_task_list.arg.unowned -->
Filter tasks by whether they have no owner; cannot be combined with owner.

<!-- key: tool.team_task_list.arg.ready -->
Optional readiness filter.

<!-- key: tool.team_task_list.arg.cursor -->
Zero-based result offset. Defaults to 0.

<!-- key: tool.team_task_list.arg.limit -->
Number of rows, 1 through 100. Defaults to 50.

<!-- key: tool.team_task_get.label -->
Get task

<!-- key: tool.team_task_get.description -->
Read the complete latest value of one shared task before changing or executing it.

<!-- key: tool.team_task_get.arg.task_id -->
Shared task id.

<!-- key: tool.team_task_update.label -->
Update task

<!-- key: tool.team_task_update.description -->
Compare-and-set a shared task action using the latest revision from team_task_get or team_task_list.

<!-- key: tool.team_task_update.arg.task_id -->
Shared task id.

<!-- key: tool.team_task_update.arg.expected_revision -->
Current task revision used as the CAS precondition.

<!-- key: tool.team_task_update.arg.action -->
Task transition to apply.

<!-- key: tool.team_task_update.arg.subject -->
Replacement title for edit.

<!-- key: tool.team_task_update.arg.description -->
Replacement details for edit.

<!-- key: tool.team_task_update.arg.blocked_by -->
Complete blocker list for set_dependencies.

<!-- key: tool.team_task_update.arg.write_scopes -->
Replacement advisory write scopes for edit.

<!-- key: tool.team_task_update.arg.owner -->
Agent name of the root or any continuable descendant for root-only reassign; omit to unassign.

<!-- key: tool.answer_dialog.label -->
Answer dialog

<!-- key: tool.answer_dialog.description -->
Answer a pending extension dialog. The agent whose extension opened it resumes with your answer. For select, value must be one of the options; for confirm, set confirmed; for input and editor, set value. Set cancel to dismiss it instead.

<!-- key: tool.answer_dialog.arg.dialog_id -->
Dialog id from the dialog message.

<!-- key: tool.answer_dialog.arg.value -->
Chosen option for select, or the text for input and editor.

<!-- key: tool.answer_dialog.arg.confirmed -->
Answer for confirm.

<!-- key: tool.answer_dialog.arg.cancel -->
Dismiss the dialog without an answer.

<!-- key: tool.pin.label -->
Pin

<!-- key: tool.pin.description -->
Pin text to your context. Pinned text is re-inserted after every compaction of your context. Returns the pin id.

<!-- key: tool.pin.arg.text -->
The exact text to keep.

<!-- key: tool.unpin.label -->
Unpin

<!-- key: tool.unpin.description -->
Remove pinned text by its pin id.

<!-- key: tool.unpin.arg.id -->
Pin id returned by pin.
