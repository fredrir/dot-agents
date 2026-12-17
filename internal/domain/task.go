package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/fredrir/dot-agents/instructions"
)

type TaskStatus string

const (
	TaskPending    TaskStatus = "pending"
	TaskInProgress TaskStatus = "in_progress"
	TaskCompleted  TaskStatus = "completed"
	TaskDeleted    TaskStatus = "deleted"
)

type TaskAction string

const (
	ActionClaim           TaskAction = "claim"
	ActionRelease         TaskAction = "release"
	ActionEdit            TaskAction = "edit"
	ActionSetDependencies TaskAction = "set_dependencies"
	ActionComplete        TaskAction = "complete"
	ActionReopen          TaskAction = "reopen"
	ActionReassign        TaskAction = "reassign"
	ActionDelete          TaskAction = "delete"
)

const (
	maxSubjectChars     = 200
	maxDescriptionChars = 16_384
)

type Member struct {
	ID   string
	Name string
}

type Task struct {
	ID          string
	Number      int64
	Revision    int64
	Subject     string
	Description string
	Status      TaskStatus
	Owner       *Member
	BlockedBy   []string
	WriteScopes []string
}

type TaskView struct {
	ID                 string   `json:"id"`
	Revision           int64    `json:"revision"`
	Subject            string   `json:"subject"`
	Description        string   `json:"description"`
	Status             string   `json:"status"`
	Owner              string   `json:"owner,omitempty"`
	BlockedBy          []string `json:"blockedBy"`
	WriteScopes        []string `json:"writeScopes"`
	Ready              bool     `json:"ready"`
	WriteScopeWarnings []string `json:"writeScopeWarnings"`
}

type CreateTask struct {
	Subject     string
	Description string
	BlockedBy   []string
	WriteScopes []string
}

type UpdateTask struct {
	TaskID           string
	ExpectedRevision int64
	Action           TaskAction
	Subject          *string
	Description      *string
	BlockedBy        []string
	HasBlockedBy     bool
	WriteScopes      []string
	HasWriteScopes   bool
	Owner            *Member
}

type Board struct {
	Tasks []Task
}

var driveLetter = regexp.MustCompile(`(?i)^[a-z]:`)

func RequiredText(value, field string, maxChars int) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", ErrorfKey(CodeTaskInvalidArgument, "error.task.required_text", map[string]any{"Field": field})
	}
	if len([]rune(text)) > maxChars {
		return "", ErrorfKey(CodeTaskInvalidArgument, "error.task.max_chars", map[string]any{"Field": field, "Max": maxChars})
	}
	return text, nil
}

func NormalizeWriteScope(value string) (string, error) {
	normalized := strings.ReplaceAll(value, `\`, "/")
	normalized = strings.TrimPrefix(normalized, "./")
	normalized = strings.TrimRight(normalized, "/")
	invalid := normalized == "" || strings.HasPrefix(normalized, "/") || driveLetter.MatchString(normalized)
	for segment := range strings.SplitSeq(normalized, "/") {
		if segment == "" || segment == "." || segment == ".." {
			invalid = true
		}
	}
	if invalid {
		return "", ErrorfKey(CodeTaskInvalidWriteScope, "error.task.invalid_write_scope", map[string]any{"Value": value})
	}
	return normalized, nil
}

func normalizeWriteScopes(values []string) ([]string, error) {
	scopes := make([]string, 0, len(values))
	for _, value := range values {
		scope, err := NormalizeWriteScope(value)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	return scopes, nil
}

func (b Board) find(id string) (Task, bool) {
	for _, task := range b.Tasks {
		if task.ID == id {
			return task, true
		}
	}
	return Task{}, false
}

func (b Board) Active() []Task {
	active := make([]Task, 0, len(b.Tasks))
	for _, task := range b.Tasks {
		if task.Status != TaskDeleted {
			active = append(active, task)
		}
	}
	return active
}

func (b Board) Get(id string) (Task, error) {
	task, ok := b.find(id)
	if !ok {
		return Task{}, ErrorfKey(CodeTaskNotFound, "error.task.not_found", map[string]any{"ID": id})
	}
	return task, nil
}

func (b Board) Ready(task Task) bool {
	for _, id := range task.BlockedBy {
		blocker, ok := b.find(id)
		if !ok || blocker.Status != TaskCompleted {
			return false
		}
	}
	return true
}

func scopesOverlap(left, right string) bool {
	return left == right || strings.HasPrefix(left, right+"/") || strings.HasPrefix(right, left+"/")
}

func (b Board) View(task Task) TaskView {
	warnings := []string{}
	for _, other := range b.Tasks {
		if other.ID == task.ID || other.Status != TaskInProgress {
			continue
		}
		if overlapsAny(task.WriteScopes, other.WriteScopes) {
			warning := instructions.Render("error.task.write_scope_warning", map[string]any{"ID": other.ID})
			if !slices.Contains(warnings, warning) {
				warnings = append(warnings, warning)
			}
		}
	}
	view := TaskView{
		ID:                 task.ID,
		Revision:           task.Revision,
		Subject:            task.Subject,
		Description:        task.Description,
		Status:             string(task.Status),
		BlockedBy:          slices.Clone(nonNil(task.BlockedBy)),
		WriteScopes:        slices.Clone(nonNil(task.WriteScopes)),
		Ready:              task.Status == TaskPending && b.Ready(task),
		WriteScopeWarnings: warnings,
	}
	if task.Owner != nil {
		view.Owner = task.Owner.Name
	}
	return view
}

func overlapsAny(left, right []string) bool {
	for _, l := range left {
		for _, r := range right {
			if scopesOverlap(l, r) {
				return true
			}
		}
	}
	return false
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func (b Board) dependencies(values []string, self string) ([]string, error) {
	result := make([]string, 0, len(values))
	for _, id := range values {
		if id == self {
			return nil, ErrorfKey(CodeTaskDependencyCycle, "error.task.self_block", nil)
		}
		if slices.Contains(result, id) {
			return nil, ErrorfKey(CodeTaskInvalidArgument, "error.task.duplicate_blocker", map[string]any{"ID": id})
		}
		blocker, ok := b.find(id)
		if !ok || blocker.Status == TaskDeleted {
			return nil, ErrorfKey(CodeTaskNotFound, "error.task.blocker_not_found", map[string]any{"ID": id})
		}
		result = append(result, id)
	}
	return result, nil
}

func (b Board) assertGraph(candidate Task) error {
	tasks := make(map[string]Task, len(b.Tasks)+1)
	for _, task := range b.Tasks {
		tasks[task.ID] = task
	}
	tasks[candidate.ID] = candidate
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var visit func(id string) error
	visit = func(id string) error {
		if visiting[id] {
			return ErrorfKey(CodeTaskDependencyCycle, "error.task.cycle", map[string]any{"ID": id})
		}
		task, ok := tasks[id]
		if visited[id] || !ok || task.Status == TaskDeleted {
			return nil
		}
		visiting[id] = true
		for _, blocker := range task.BlockedBy {
			if err := visit(blocker); err != nil {
				return err
			}
		}
		delete(visiting, id)
		visited[id] = true
		return nil
	}
	for id := range tasks {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

func (b Board) Create(number int64, request CreateTask, maxTasks int) (Task, error) {
	if len(b.Active()) >= maxTasks {
		return Task{}, ErrorfKey(CodeTaskLimit, "error.task.limit", map[string]any{"Max": maxTasks})
	}
	subject, err := RequiredText(request.Subject, "subject", maxSubjectChars)
	if err != nil {
		return Task{}, err
	}
	description, err := RequiredText(request.Description, "description", maxDescriptionChars)
	if err != nil {
		return Task{}, err
	}
	blockedBy, err := b.dependencies(request.BlockedBy, "")
	if err != nil {
		return Task{}, err
	}
	scopes, err := normalizeWriteScopes(request.WriteScopes)
	if err != nil {
		return Task{}, err
	}
	task := Task{
		ID:          fmt.Sprintf("task-%d", number),
		Number:      number,
		Revision:    1,
		Subject:     subject,
		Description: description,
		Status:      TaskPending,
		BlockedBy:   blockedBy,
		WriteScopes: scopes,
	}
	return task, b.assertGraph(task)
}

func (b Board) Update(caller Member, isLead bool, request UpdateTask) (Task, error) {
	current, ok := b.find(request.TaskID)
	if !ok {
		return Task{}, ErrorfKey(CodeTaskNotFound, "error.task.not_found", map[string]any{"ID": request.TaskID})
	}
	if current.Revision != request.ExpectedRevision {
		return Task{}, ErrorfKey(CodeTaskStaleRevision, "error.task.stale_revision_current", map[string]any{
			"ID":       current.ID,
			"Revision": request.ExpectedRevision,
			"Current":  current.Revision,
		})
	}
	if current.Status == TaskDeleted {
		return Task{}, ErrorfKey(CodeTaskDeleted, "error.task.deleted", map[string]any{"ID": current.ID})
	}
	next, err := b.transition(current, caller, isLead, request)
	if err != nil {
		return Task{}, err
	}
	next.Revision = current.Revision + 1
	return next, b.assertGraph(next)
}

func (b Board) transition(current Task, caller Member, isLead bool, request UpdateTask) (Task, error) {
	owner := current.Owner != nil && current.Owner.ID == caller.ID
	authorizeOwner := func() error {
		if !isLead && !owner {
			return ErrorfKey(CodeTaskUnauthorized, "error.task.unauthorized", nil)
		}
		return nil
	}
	next := current
	switch request.Action {
	case ActionClaim:
		if current.Owner != nil && current.Owner.ID != caller.ID {
			return Task{}, ErrorfKey(CodeTaskAlreadyClaimed, "error.task.already_claimed", map[string]any{"ID": current.ID})
		}
		if current.Status != TaskPending || !b.Ready(current) {
			return Task{}, ErrorfKey(CodeTaskBlocked, "error.task.not_ready_claim", map[string]any{"ID": current.ID})
		}
		claimant := caller
		next.Status, next.Owner = TaskInProgress, &claimant
	case ActionRelease:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		if current.Status != TaskInProgress {
			return Task{}, ErrorfKey(CodeTaskInvalidTransition, "error.task.release_in_progress", nil)
		}
		next.Status, next.Owner = TaskPending, nil
	case ActionEdit:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		return b.edit(current, request)
	case ActionSetDependencies:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		if !request.HasBlockedBy {
			return Task{}, ErrorfKey(CodeTaskInvalidArgument, "error.task.set_dependencies_requires_blocked_by", nil)
		}
		blockedBy, err := b.dependencies(request.BlockedBy, current.ID)
		if err != nil {
			return Task{}, err
		}
		next.BlockedBy = blockedBy
	case ActionComplete:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		if current.Status != TaskInProgress {
			return Task{}, ErrorfKey(CodeTaskInvalidTransition, "error.task.complete_in_progress", nil)
		}
		next.Status = TaskCompleted
	case ActionReopen:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		if current.Status != TaskCompleted {
			return Task{}, ErrorfKey(CodeTaskInvalidTransition, "error.task.reopen_completed", nil)
		}
		next.Status, next.Owner = TaskPending, nil
	case ActionReassign:
		return b.reassign(current, isLead, request.Owner)
	case ActionDelete:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		for _, task := range b.Tasks {
			if task.Status != TaskDeleted && task.ID != current.ID && slices.Contains(task.BlockedBy, current.ID) {
				return Task{}, ErrorfKey(CodeTaskHasDependents, "error.task.has_dependents", map[string]any{"ID": current.ID, "Other": task.ID})
			}
		}
		next.Status = TaskDeleted
	default:
		return Task{}, ErrorfKey(CodeTaskInvalidArgument, "error.task.unsupported_action", map[string]any{"Action": request.Action})
	}
	return next, nil
}

func (b Board) edit(current Task, request UpdateTask) (Task, error) {
	if request.Subject == nil && request.Description == nil && !request.HasWriteScopes {
		return Task{}, ErrorfKey(CodeTaskInvalidArgument, "error.task.edit_requires_field", nil)
	}
	next := current
	if request.Subject != nil {
		subject, err := RequiredText(*request.Subject, "subject", maxSubjectChars)
		if err != nil {
			return Task{}, err
		}
		next.Subject = subject
	}
	if request.Description != nil {
		description, err := RequiredText(*request.Description, "description", maxDescriptionChars)
		if err != nil {
			return Task{}, err
		}
		next.Description = description
	}
	if request.HasWriteScopes {
		scopes, err := normalizeWriteScopes(request.WriteScopes)
		if err != nil {
			return Task{}, err
		}
		next.WriteScopes = scopes
	}
	return next, nil
}

func (b Board) reassign(current Task, isLead bool, owner *Member) (Task, error) {
	if !isLead {
		return Task{}, ErrorfKey(CodeLeadRequired, "error.task.lead_required", nil)
	}
	if current.Status != TaskPending && current.Status != TaskInProgress {
		return Task{}, ErrorfKey(CodeTaskInvalidTransition, "error.task.reassign_status", nil)
	}
	next := current
	if owner == nil {
		next.Status, next.Owner = TaskPending, nil
		return next, nil
	}
	if !b.Ready(current) {
		return Task{}, ErrorfKey(CodeTaskBlocked, "error.task.blocked", map[string]any{"ID": current.ID})
	}
	assignee := *owner
	next.Status, next.Owner = TaskInProgress, &assignee
	return next, nil
}
