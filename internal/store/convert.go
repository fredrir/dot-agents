package store

import (
	"encoding/json"
	"fmt"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

func TaskFromRow(row storedb.Task) (domain.Task, error) {
	task := domain.Task{
		ID:          row.ID,
		Number:      row.Number,
		Revision:    row.Revision,
		Subject:     row.Subject,
		Description: row.Description,
		Status:      domain.TaskStatus(row.Status),
	}
	if err := json.Unmarshal([]byte(row.BlockedBy), &task.BlockedBy); err != nil {
		return domain.Task{}, fmt.Errorf("task %s blocked_by: %w", row.ID, err)
	}
	if err := json.Unmarshal([]byte(row.WriteScopes), &task.WriteScopes); err != nil {
		return domain.Task{}, fmt.Errorf("task %s write_scopes: %w", row.ID, err)
	}
	if row.OwnerID != "" {
		task.Owner = &domain.Member{ID: row.OwnerID, Name: row.OwnerName}
	}
	return task, nil
}

func TasksFromRows(rows []storedb.Task) (domain.Board, error) {
	board := domain.Board{Tasks: make([]domain.Task, 0, len(rows))}
	for _, row := range rows {
		task, err := TaskFromRow(row)
		if err != nil {
			return domain.Board{}, err
		}
		board.Tasks = append(board.Tasks, task)
	}
	return board, nil
}

type TaskColumns struct {
	OwnerID     string
	OwnerName   string
	BlockedBy   string
	WriteScopes string
}

func ColumnsOf(task domain.Task) (TaskColumns, error) {
	blockedBy, err := json.Marshal(nonNil(task.BlockedBy))
	if err != nil {
		return TaskColumns{}, fmt.Errorf("encode blocked_by: %w", err)
	}
	writeScopes, err := json.Marshal(nonNil(task.WriteScopes))
	if err != nil {
		return TaskColumns{}, fmt.Errorf("encode write_scopes: %w", err)
	}
	columns := TaskColumns{BlockedBy: string(blockedBy), WriteScopes: string(writeScopes)}
	if task.Owner != nil {
		columns.OwnerID, columns.OwnerName = task.Owner.ID, task.Owner.Name
	}
	return columns, nil
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
