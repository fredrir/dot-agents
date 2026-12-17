<!-- key: message.agent_message -->
Agent {{.Sender}} sent a message: {{.Text}}

<!-- key: settlement.completed -->
Background subagent {{.Child}} finished and will do no further work unless you send it more.

<!-- key: settlement.aborted -->
Background subagent {{.Child}} was stopped before it finished.

<!-- key: settlement.max_tokens -->
Background subagent {{.Child}} ran out of room before it finished.

<!-- key: settlement.refusal -->
Background subagent {{.Child}} declined the task.

<!-- key: settlement.error -->
Background subagent {{.Child}} failed before it finished.

<!-- key: settlement.abnormal -->
Background subagent {{.Child}} ended abnormally ({{.Reason}}) before it finished.

<!-- key: settlement.closing_omitted -->
It sent you a message just before finishing, so its closing message is omitted.

<!-- key: settlement.closing_missing -->
It left no closing message.

<!-- key: settlement.closing_header -->
Its closing message:

<!-- key: restart.notice -->
Your process was restarted after an interruption. Your previous turn did not finish.

<!-- key: restart.wait -->
Your wait_agent call was interrupted by the restart.

<!-- key: compaction.marker -->
Your context was compacted ({{.Tokens}} tokens summarized). The full transcript is kept at {{.Session}}.

<!-- key: compaction.pinned_header -->
Pinned context:

<!-- key: compaction.pin_line -->
[pin {{.ID}}] {{.Text}}

<!-- key: compaction.fallback_marker -->
Your context was compacted ({{.Tokens}} tokens summarized). The full transcript is preserved.

<!-- key: dialog.responder -->
An extension in your session opened a {{.Method}} dialog while your last tool call was running. That turn is paused until the dialog is answered. Answer it with answer_dialog using dialog_id {{.ID}}. Only answer_dialog is available here; if you do not answer, the dialog goes to agent {{printf "%q" .Parent}}.

<!-- key: dialog.escalated -->
An extension in agent {{printf "%q" .Child}} opened a {{.Method}} dialog that it did not answer. {{printf "%q" .Child}} is paused until the dialog is answered. Answer it with answer_dialog using dialog_id {{.ID}}.

<!-- key: dialog.details.title -->
Title: {{.Title}}

<!-- key: dialog.details.message -->
Message: {{.Message}}

<!-- key: dialog.details.options_header -->
Options:

<!-- key: dialog.details.option -->
- {{.Option}}

<!-- key: dialog.details.placeholder -->
Placeholder: {{.Placeholder}}

<!-- key: dialog.details.prefill -->
Prefilled text:
{{.Prefill}}

<!-- key: dialog.details.timeout -->
Expires in {{.Seconds}} seconds.

<!-- key: dialog.responder_only -->
only answer_dialog is available while answering a dialog

<!-- key: dialog.answered -->
answered dialog {{.ID}}

<!-- key: render.started_subagent -->
started subagent {{.Name}}

<!-- key: render.message_delivered -->
message delivered to agent {{.Agent}}

<!-- key: render.interrupt_requested -->
interrupt requested for agent {{.Agent}}

<!-- key: render.agent_row -->
{{.Name}} [{{.Status}}]{{.Description}}

<!-- key: policy.plan_blocked -->
plan mode: no changes were made; present a plan and ask the user to switch modes (alt+m).

attempted: {{.Action}} ({{.Class}})

<!-- key: policy.denied -->
permission denied: {{.Tool}} was not run. The user declined this action; continue without it or ask the user.

<!-- key: policy.cancelled -->
permission denied: {{.Tool}} was not run because the request was cancelled.

<!-- key: policy.timed_out -->
approval timed out; no changes were made: {{.Tool}} was not run. Ask the user how to proceed.

<!-- key: policy.child_approval -->
approval required by the parent/user for {{.Action}}; choose a safer alternative or report back.

<!-- key: policy.paused -->
paused after repeated denials; ask the user for direction. {{.Tool}} was not run.

<!-- key: agent.root_description -->
root agent

<!-- key: agent.aborted_result -->
aborted by the user

<!-- key: agent.unknown_tool -->
unknown tool {{.Name}}

<!-- key: tool.unknown_quoted -->
unknown tool {{printf "%q" .Name}}

<!-- key: kernel.truncated_notice -->
{{.Head}}

[truncated: {{.Kept}} of {{.Total}} bytes; the rest was dropped]

<!-- key: kernel.process_exited -->
process exited

<!-- key: runtime.prompt_rejected -->
prompt rejected
