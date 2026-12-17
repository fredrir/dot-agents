package kernel

import (
	"context"
	"fmt"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const (
	listDefaultLimit = 50
	listMaxLimit     = 100
)

type taskCreateArgs struct {
	Subject     string   `json:"subject"`
	Description string   `json:"description"`
	BlockedBy   []string `json:"blocked_by"`
	WriteScopes []string `json:"write_scopes"`
}

type taskListArgs struct {
	Status  *string `json:"status"`
	Owner   *string `json:"owner"`
	Unowned *bool   `json:"unowned"`
	Ready   *bool   `json:"ready"`
	Cursor  *int    `json:"cursor"`
	Limit   *int    `json:"limit"`
}

type taskGetArgs struct {
	TaskID string `json:"task_id"`
}

type taskUpdateArgs struct {
	TaskID           string    `json:"task_id"`
	ExpectedRevision int64     `json:"expected_revision"`
	Action           string    `json:"action"`
	Subject          *string   `json:"subject"`
	Description      *string   `json:"description"`
	BlockedBy        *[]string `json:"blocked_by"`
	WriteScopes      *[]string `json:"write_scopes"`
	Owner            *string   `json:"owner"`
}

func (k *Kernel) board(ctx context.Context, q *storedb.Queries) (domain.Board, error) {
	rows, err := q.ListTasks(ctx, k.team)
	if err != nil {
		return domain.Board{}, fmt.Errorf("list tasks: %w", err)
	}
	return store.TasksFromRows(rows)
}

func member(row storedb.Agent) domain.Member {
	return domain.Member{ID: row.ID, Name: domain.Address(row.Path)}
}

func (k *Kernel) taskCreate(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[taskCreateArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	k.mu.Lock()
	maxTasks := k.settings.MaxTasks
	k.mu.Unlock()
	var view domain.TaskView
	err = k.tx(ctx, func(q *storedb.Queries) error {
		board, err := k.board(ctx, q)
		if err != nil {
			return err
		}
		number, err := q.TakeTaskNumber(ctx, k.team)
		if err != nil {
			return fmt.Errorf("task number: %w", err)
		}
		task, err := board.Create(number, domain.CreateTask{
			Subject: args.Subject, Description: args.Description, BlockedBy: args.BlockedBy, WriteScopes: args.WriteScopes,
		}, maxTasks)
		if err != nil {
			return err
		}
		columns, err := store.ColumnsOf(task)
		if err != nil {
			return err
		}
		if err := q.InsertTask(ctx, storedb.InsertTaskParams{
			TeamID: k.team, ID: task.ID, Number: task.Number, Revision: task.Revision, Subject: task.Subject,
			Description: task.Description, Status: string(task.Status), OwnerID: columns.OwnerID,
			OwnerName: columns.OwnerName, BlockedBy: columns.BlockedBy, WriteScopes: columns.WriteScopes, Now: k.nowMS(),
		}); err != nil {
			return fmt.Errorf("insert task: %w", err)
		}
		view = board.View(task)
		return appendJournal(ctx, q, k.team, caller.ID, "task_created", view, k.nowMS())
	})
	if err != nil {
		return ToolResult{}, err
	}
	return structured(view)
}

func (k *Kernel) taskList(ctx context.Context, _ storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[taskListArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	cursor, limit := 0, listDefaultLimit
	if args.Cursor != nil {
		cursor = *args.Cursor
	}
	if args.Limit != nil {
		limit = *args.Limit
	}
	if cursor < 0 {
		return ToolResult{}, domain.Errorf(domain.CodeTaskInvalidArgument, "%s", instructions.Text("error.task.cursor_negative"))
	}
	if limit < 1 || limit > listMaxLimit {
		return ToolResult{}, domain.Errorf(domain.CodeTaskInvalidArgument, "%s", instructions.Text("error.task.limit_range"))
	}
	if args.Owner != nil && args.Unowned != nil {
		return ToolResult{}, domain.Errorf(domain.CodeTaskInvalidArgument, "%s", instructions.Text("error.task.filters_combined"))
	}
	ownerID := ""
	if args.Owner != nil {
		owner, err := k.agentByAddress(ctx, *args.Owner)
		if err != nil {
			return ToolResult{}, err
		}
		ownerID = owner.ID
	}
	board, err := k.board(ctx, k.store.Q())
	if err != nil {
		return ToolResult{}, err
	}
	filtered := []domain.TaskView{}
	for _, task := range board.Active() {
		view := board.View(task)
		owned := task.Owner != nil
		switch {
		case args.Status != nil && string(task.Status) != *args.Status:
		case ownerID != "" && (!owned || task.Owner.ID != ownerID):
		case args.Unowned != nil && owned == *args.Unowned:
		case args.Ready != nil && view.Ready != *args.Ready:
		default:
			filtered = append(filtered, view)
		}
	}
	end := min(cursor+limit, len(filtered))
	page := []domain.TaskView{}
	if cursor < len(filtered) {
		page = filtered[cursor:end]
	}
	result := map[string]any{"tasks": page}
	if cursor+limit < len(filtered) {
		result["nextCursor"] = cursor + limit
	}
	return structured(result)
}

func (k *Kernel) taskGet(ctx context.Context, _ storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[taskGetArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	board, err := k.board(ctx, k.store.Q())
	if err != nil {
		return ToolResult{}, err
	}
	task, err := board.Get(args.TaskID)
	if err != nil {
		return ToolResult{}, err
	}
	return structured(board.View(task))
}

func (k *Kernel) taskUpdate(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[taskUpdateArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	request := domain.UpdateTask{
		TaskID: args.TaskID, ExpectedRevision: args.ExpectedRevision, Action: domain.TaskAction(args.Action),
		Subject: args.Subject, Description: args.Description,
	}
	if args.BlockedBy != nil {
		request.BlockedBy, request.HasBlockedBy = *args.BlockedBy, true
	}
	if args.WriteScopes != nil {
		request.WriteScopes, request.HasWriteScopes = *args.WriteScopes, true
	}
	if args.Owner != nil {
		owner, err := k.agentByAddress(ctx, *args.Owner)
		if err != nil {
			return ToolResult{}, domain.Errorf(domain.CodeMemberNotFound, "%s", instructions.Render("error.task.owner_not_descendant", map[string]any{"Owner": *args.Owner}))
		}
		assignee := member(owner)
		request.Owner = &assignee
	}
	var view domain.TaskView
	err = k.tx(ctx, func(q *storedb.Queries) error {
		board, err := k.board(ctx, q)
		if err != nil {
			return err
		}
		next, err := board.Update(member(caller), caller.ID == k.rootID, request)
		if err != nil {
			return err
		}
		columns, err := store.ColumnsOf(next)
		if err != nil {
			return err
		}
		updated, err := q.UpdateTask(ctx, storedb.UpdateTaskParams{
			Revision: next.Revision, Subject: next.Subject, Description: next.Description, Status: string(next.Status),
			OwnerID: columns.OwnerID, OwnerName: columns.OwnerName, BlockedBy: columns.BlockedBy,
			WriteScopes: columns.WriteScopes, Now: k.nowMS(), TeamID: k.team, ID: next.ID,
			ExpectedRevision: args.ExpectedRevision,
		})
		if err != nil {
			return fmt.Errorf("update task: %w", err)
		}
		if updated == 0 {
			return domain.Errorf(domain.CodeTaskStaleRevision, "%s", instructions.Render("error.task.stale_revision", map[string]any{
				"ID": next.ID, "Revision": args.ExpectedRevision,
			}))
		}
		view = board.View(next)
		return appendJournal(ctx, q, k.team, caller.ID, "task_updated", map[string]any{"action": args.Action, "task": view}, k.nowMS())
	})
	if err != nil {
		return ToolResult{}, err
	}
	return structured(view)
}
