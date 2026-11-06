package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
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
		return "", Errorf(CodeTaskInvalidArgument, "%s must be non-empty", field)
	}
	if len([]rune(text)) > maxChars {
		return "", Errorf(CodeTaskInvalidArgument, "%s exceeds %d characters", field, maxChars)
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
		return "", Errorf(CodeTaskInvalidWriteScope, "invalid workspace-relative write scope %q", value)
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
		return Task{}, Errorf(CodeTaskNotFound, "team task %q not found", id)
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
			warning := fmt.Sprintf("write scopes overlap with %s", other.ID)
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
			return nil, Errorf(CodeTaskDependencyCycle, "a team task cannot block itself")
		}
		if slices.Contains(result, id) {
			return nil, Errorf(CodeTaskInvalidArgument, "duplicate blocker %q", id)
		}
		blocker, ok := b.find(id)
		if !ok || blocker.Status == TaskDeleted {
			return nil, Errorf(CodeTaskNotFound, "blocker task %q not found", id)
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
			return Errorf(CodeTaskDependencyCycle, "task dependency cycle includes %q", id)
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
		return Task{}, Errorf(CodeTaskLimit, "Team task limit %d reached", maxTasks)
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
		return Task{}, Errorf(CodeTaskNotFound, "team task %q not found", request.TaskID)
	}
	if current.Revision != request.ExpectedRevision {
		return Task{}, Errorf(CodeTaskStaleRevision, "stale team task %q revision %d; current revision is %d",
			current.ID, request.ExpectedRevision, current.Revision)
	}
	if current.Status == TaskDeleted {
		return Task{}, Errorf(CodeTaskDeleted, "team task %q is deleted", current.ID)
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
			return Errorf(CodeTaskUnauthorized, "task mutation requires its owner or Team Lead")
		}
		return nil
	}
	next := current
	switch request.Action {
	case ActionClaim:
		if current.Owner != nil && current.Owner.ID != caller.ID {
			return Task{}, Errorf(CodeTaskAlreadyClaimed, "team task %q is owned by another member", current.ID)
		}
		if current.Status != TaskPending || !b.Ready(current) {
			return Task{}, Errorf(CodeTaskBlocked, "team task %q is not ready to claim", current.ID)
		}
		claimant := caller
		next.Status, next.Owner = TaskInProgress, &claimant
	case ActionRelease:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		if current.Status != TaskInProgress {
			return Task{}, Errorf(CodeTaskInvalidTransition, "only an in-progress task can be released")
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
			return Task{}, Errorf(CodeTaskInvalidArgument, "set_dependencies requires blocked_by")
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
			return Task{}, Errorf(CodeTaskInvalidTransition, "only an in-progress task can complete")
		}
		next.Status = TaskCompleted
	case ActionReopen:
		if err := authorizeOwner(); err != nil {
			return Task{}, err
		}
		if current.Status != TaskCompleted {
			return Task{}, Errorf(CodeTaskInvalidTransition, "only a completed task can reopen")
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
				return Task{}, Errorf(CodeTaskHasDependents, "team task %q still blocks %q", current.ID, task.ID)
			}
		}
		next.Status = TaskDeleted
	default:
		return Task{}, Errorf(CodeTaskInvalidArgument, "unsupported task action %s", request.Action)
	}
	return next, nil
}

func (b Board) edit(current Task, request UpdateTask) (Task, error) {
	if request.Subject == nil && request.Description == nil && !request.HasWriteScopes {
		return Task{}, Errorf(CodeTaskInvalidArgument, "task edit requires subject, description, or write_scopes")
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
		return Task{}, Errorf(CodeLeadRequired, "only the Team Lead can reassign tasks")
	}
	if current.Status != TaskPending && current.Status != TaskInProgress {
		return Task{}, Errorf(CodeTaskInvalidTransition, "only a pending or in-progress task can be reassigned")
	}
	next := current
	if owner == nil {
		next.Status, next.Owner = TaskPending, nil
		return next, nil
	}
	if !b.Ready(current) {
		return Task{}, Errorf(CodeTaskBlocked, "team task %q is blocked", current.ID)
	}
	assignee := *owner
	next.Status, next.Owner = TaskInProgress, &assignee
	return next, nil
}
