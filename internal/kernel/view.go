package kernel

import (
	"context"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type EventKind int

const (
	EventInbox EventKind = iota + 1
	EventAgent
)

type Event struct {
	Kind    EventKind
	AgentID string
	Agent   *AgentView
}

type Usage struct {
	Input      int64
	Output     int64
	CacheRead  int64
	CacheWrite int64
}

type AgentView struct {
	ID             string
	Name           string
	Parent         string
	Status         domain.Status
	Description    string
	CurrentTool    string
	Turns          int64
	ToolCalls      int64
	Usage          Usage
	ContextTokens  int64
	StartedAtMS    int64
	UpdatedAtMS    int64
	LastError      string
	LastStopReason string
	Depth          int32
	SessionFile    string
}

func viewOf(row storedb.Agent, parentAddress string) AgentView {
	return AgentView{
		ID:          row.ID,
		Name:        domain.Address(row.Path),
		Parent:      parentAddress,
		Status:      domain.Status(row.Status),
		Description: row.Description,
		CurrentTool: row.CurrentTool,
		Turns:       row.Turns,
		ToolCalls:   row.ToolCalls,
		Usage: Usage{
			Input: row.InputTokens, Output: row.OutputTokens, CacheRead: row.CacheRead, CacheWrite: row.CacheWrite,
		},
		ContextTokens:  row.ContextTokens,
		StartedAtMS:    row.StartedAt,
		UpdatedAtMS:    row.UpdatedAt,
		LastError:      row.LastError,
		LastStopReason: row.LastStopReason,
		Depth:          int32(row.Depth),
		SessionFile:    row.SessionFile,
	}
}

func parentAddressOf(row storedb.Agent) string {
	if row.Path == "" {
		return ""
	}
	parent := row.Path
	for i := len(parent) - 1; i >= 0; i-- {
		if parent[i] == '/' {
			return domain.Address(parent[:i])
		}
	}
	return domain.RootName
}

func (k *Kernel) Snapshot(ctx context.Context) ([]AgentView, error) {
	rows, err := k.store.Q().ListAgents(ctx, k.team)
	if err != nil {
		return nil, err
	}
	views := make([]AgentView, 0, len(rows))
	for _, row := range treeOrder(rows) {
		view := viewOf(row, parentAddressOf(row))
		if row.ID == k.rootID {
			view.Status = k.rootStatus()
		}
		views = append(views, view)
	}
	return views, nil
}

func (k *Kernel) rootStatus() domain.Status {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.rootRunning {
		return domain.StatusRunning
	}
	return domain.StatusIdle
}

// treeOrder lists agents depth-first, children in creation order.
func treeOrder(rows []storedb.Agent) []storedb.Agent {
	children := map[string][]storedb.Agent{}
	var roots []storedb.Agent
	for _, row := range rows {
		if parent := parentID(row); parent != "" {
			children[parent] = append(children[parent], row)
		} else {
			roots = append(roots, row)
		}
	}
	ordered := make([]storedb.Agent, 0, len(rows))
	var walk func(row storedb.Agent)
	walk = func(row storedb.Agent) {
		ordered = append(ordered, row)
		for _, kid := range children[row.ID] {
			walk(kid)
		}
	}
	for _, root := range roots {
		walk(root)
	}
	return ordered
}

func (k *Kernel) publishAgent(ctx context.Context, id string) {
	row, err := k.store.Q().GetAgent(ctx, id)
	if err != nil {
		return
	}
	k.publishRow(row)
}

// publishRow broadcasts one already-read row, so callers that need the row for
// another purpose do not fetch it twice.
func (k *Kernel) publishRow(row storedb.Agent) {
	view := viewOf(row, parentAddressOf(row))
	if row.ID == k.rootID {
		view.Status = k.rootStatus()
	}
	k.bus.Publish(Event{Kind: EventAgent, AgentID: row.ID, Agent: &view})
}
