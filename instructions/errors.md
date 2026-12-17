<!-- key: error.agent.name_invalid -->
agent name {{printf "%q" .Requested}} is invalid; use 1-32 lower-case letters, digits, or hyphens starting with a letter, other than {{printf "%q" .Root}}

<!-- key: error.agent.name_duplicate -->
agent name {{printf "%q" .Requested}} is already used by another subagent you created; choose another name

<!-- key: error.task.required_text -->
{{.Field}} must be non-empty

<!-- key: error.task.max_chars -->
{{.Field}} exceeds {{.Max}} characters

<!-- key: error.task.invalid_write_scope -->
invalid workspace-relative write scope {{printf "%q" .Value}}

<!-- key: error.task.not_found -->
team task {{printf "%q" .ID}} not found

<!-- key: error.task.self_block -->
a team task cannot block itself

<!-- key: error.task.duplicate_blocker -->
duplicate blocker {{printf "%q" .ID}}

<!-- key: error.task.blocker_not_found -->
blocker task {{printf "%q" .ID}} not found

<!-- key: error.task.cycle -->
task dependency cycle includes {{printf "%q" .ID}}

<!-- key: error.task.limit -->
Team task limit {{.Max}} reached

<!-- key: error.task.stale_revision_current -->
stale team task {{printf "%q" .ID}} revision {{.Revision}}; current revision is {{.Current}}

<!-- key: error.task.stale_revision -->
stale team task {{printf "%q" .ID}} revision {{.Revision}}

<!-- key: error.task.deleted -->
team task {{printf "%q" .ID}} is deleted

<!-- key: error.task.unauthorized -->
task mutation requires its owner or Team Lead

<!-- key: error.task.already_claimed -->
team task {{printf "%q" .ID}} is owned by another member

<!-- key: error.task.not_ready_claim -->
team task {{printf "%q" .ID}} is not ready to claim

<!-- key: error.task.release_in_progress -->
only an in-progress task can be released

<!-- key: error.task.set_dependencies_requires_blocked_by -->
set_dependencies requires blocked_by

<!-- key: error.task.complete_in_progress -->
only an in-progress task can complete

<!-- key: error.task.reopen_completed -->
only a completed task can reopen

<!-- key: error.task.has_dependents -->
team task {{printf "%q" .ID}} still blocks {{printf "%q" .Other}}

<!-- key: error.task.unsupported_action -->
unsupported task action {{.Action}}

<!-- key: error.task.edit_requires_field -->
task edit requires subject, description, or write_scopes

<!-- key: error.task.lead_required -->
only the Team Lead can reassign tasks

<!-- key: error.task.reassign_status -->
only a pending or in-progress task can be reassigned

<!-- key: error.task.blocked -->
team task {{printf "%q" .ID}} is blocked

<!-- key: error.task.write_scope_warning -->
write scopes overlap with {{.ID}}

<!-- key: error.kernel.invalid_arguments -->
invalid arguments: {{.Err}}

<!-- key: error.delegate.required -->
description and prompt are required

<!-- key: error.delegate.fork_unavailable -->
fork snapshot unavailable for this conversation

<!-- key: error.delegate.depth_limit -->
delegation depth limit reached: current {{.Current}}, maximum {{.Max}}

<!-- key: error.delegate.cwd_tilde -->
cannot expand ~: {{.Err}}

<!-- key: error.delegate.cwd_not_found -->
cwd not found: {{.Path}}

<!-- key: error.delegate.cwd_outside -->
cwd must stay inside your workspace: {{.Path}}

<!-- key: error.delegate.send_self -->
send_message needs another agent, not yourself

<!-- key: error.kernel.not_created_under_you -->
agent {{printf "%q" .Address}} was not created under you

<!-- key: error.kernel.not_in_subtree -->
agent {{printf "%q" .Address}} is not in your subtree

<!-- key: error.kernel.agent_not_found -->
agent {{.ID}} not found

<!-- key: error.kernel.agent_address_not_found -->
agent {{printf "%q" .Address}} not found in this subagent tree

<!-- key: error.wait.timeout_range -->
timeout_ms must be an integer from 10000 through 3600000

<!-- key: error.wait.kernel_stopped -->
wait_agent ended because the kernel stopped

<!-- key: error.task.cursor_negative -->
cursor must be a non-negative safe integer

<!-- key: error.task.limit_range -->
limit must be an integer from 1 through 100

<!-- key: error.task.filters_combined -->
owner and unowned filters cannot be combined

<!-- key: error.task.owner_not_descendant -->
agent {{printf "%q" .Owner}} is not a continuable descendant of this task board's root

<!-- key: error.dialog.one_answer -->
set exactly one of value, confirmed, or cancel

<!-- key: error.dialog.confirm_requires -->
confirm dialogs take confirmed

<!-- key: error.dialog.method_requires_value -->
{{.Method}} dialogs take value

<!-- key: error.dialog.value_options -->
value must be one of: {{.Options}}

<!-- key: error.dialog.not_found -->
dialog {{.ID}} not found

<!-- key: error.dialog.status -->
dialog {{.ID}} is {{.Status}}

<!-- key: error.dialog.not_waiting_for_you -->
dialog {{.ID}} is not waiting for you

<!-- key: error.dialog.lease_moved -->
dialog {{.ID}} responder lease moved

<!-- key: error.dialog.not_your_dialog -->
dialog {{.ID}} is not your dialog

<!-- key: error.dialog.only_your_dialog -->
you can only answer dialog {{.ID}}

<!-- key: error.dialog.not_pending -->
dialog {{.ID}} is no longer pending
