package kernel

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/receipt"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const (
	pinAuthorModel = "model"
	pinAuthorUser  = "user"
)

type RequestRecord struct {
	Caller       Caller
	Payload      []byte
	ContextFiles []receipt.ContextFile
	Skills       []string
}

type UsageRecord struct {
	Caller        Caller
	Usage         Usage
	ContextTokens int64
}

type CompactionRecord struct {
	Caller           Caller
	TokensBefore     int64
	Summary          string
	FirstKeptEntryID string
}

type pinArgs struct {
	Text string `json:"text"`
}

type unpinArgs struct {
	ID int64 `json:"id"`
}

func (k *Kernel) RecordRequest(ctx context.Context, record RequestRecord) error {
	if err := k.checkLease(ctx, record.Caller); err != nil {
		return err
	}
	breakdown, err := receipt.Analyze(record.Payload)
	if err != nil {
		return domain.Errorf(domain.CodeInvalidArgument, "receipt: %v", err)
	}
	path, err := k.writePayload(record.Caller.AgentID, record.Payload)
	if err != nil {
		return err
	}
	encoded := map[string]any{"breakdown": breakdown, "files": record.ContextFiles, "skills": record.Skills}
	columns := map[string]string{}
	for key, value := range encoded {
		text, err := jsonText(value)
		if err != nil {
			return err
		}
		columns[key] = text
	}
	return k.leasedTx(ctx, record.Caller, func(q *storedb.Queries) error {
		return q.UpsertReceipt(ctx, storedb.UpsertReceiptParams{
			AgentID: record.Caller.AgentID, Now: k.nowMS(), PayloadPath: path, PayloadBytes: int64(len(record.Payload)),
			Breakdown: columns["breakdown"], ContextFiles: columns["files"], Skills: columns["skills"],
		})
	})
}

func (k *Kernel) writePayload(agentID string, payload []byte) (string, error) {
	dir := k.layout.Receipts(k.team)
	if err := paths.Ensure(dir); err != nil {
		return "", err
	}
	final := filepath.Join(dir, agentID+".json")
	temp, err := os.CreateTemp(dir, agentID+"-*.tmp")
	if err != nil {
		return "", fmt.Errorf("receipt temp: %w", err)
	}
	_, writeErr := temp.Write(payload)
	closeErr := temp.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(temp.Name())
		return "", fmt.Errorf("write receipt: %w %w", writeErr, closeErr)
	}
	if err := os.Rename(temp.Name(), final); err != nil {
		return "", fmt.Errorf("commit receipt: %w", err)
	}
	return final, nil
}

func (k *Kernel) RecordUsage(ctx context.Context, record UsageRecord) error {
	err := k.leasedTx(ctx, record.Caller, func(q *storedb.Queries) error {
		if err := q.AddAgentUsage(ctx, storedb.AddAgentUsageParams{
			ID: record.Caller.AgentID, Input: record.Usage.Input, Output: record.Usage.Output,
			CacheRead: record.Usage.CacheRead, CacheWrite: record.Usage.CacheWrite,
			ContextTokens: record.ContextTokens, Now: k.nowMS(),
		}); err != nil {
			return err
		}
		return q.SetReceiptUsage(ctx, storedb.SetReceiptUsageParams{
			AgentID: record.Caller.AgentID, InputTokens: record.Usage.Input + record.Usage.CacheRead, CacheRead: record.Usage.CacheRead,
		})
	})
	if err != nil {
		return err
	}
	k.publishAgent(ctx, record.Caller.AgentID)
	return nil
}

// RecordCompaction journals the compaction and returns the marker the bridge re-inserts with pins.
func (k *Kernel) RecordCompaction(ctx context.Context, record CompactionRecord) (string, error) {
	if err := k.checkLease(ctx, record.Caller); err != nil {
		return "", err
	}
	row, err := k.agent(ctx, record.Caller.AgentID)
	if err != nil {
		return "", err
	}
	pins, err := k.pins(ctx, row.ID)
	if err != nil {
		return "", err
	}
	k.journal(ctx, row.ID, "compacted", map[string]any{
		"tokensBefore": record.TokensBefore, "firstKeptEntryId": record.FirstKeptEntryID, "summary": record.Summary,
	})
	return protocol.CompactionMarker(k.identityOf(row), record.TokensBefore, row.SessionFile, pins), nil
}

func (k *Kernel) identityOf(row storedb.Agent) string {
	if row.ID == k.rootID {
		return protocol.RootIdentity()
	}
	k.mu.Lock()
	maxDepth := k.settings.MaxDepth
	k.mu.Unlock()
	return protocol.ChildIdentity(parentAddressOf(row), domain.Address(row.Path), int(row.Depth), maxDepth)
}

func (k *Kernel) pins(ctx context.Context, agentID string) ([]protocol.Pin, error) {
	rows, err := k.store.Q().ListPins(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("list pins: %w", err)
	}
	pins := make([]protocol.Pin, 0, len(rows))
	for _, row := range rows {
		pins = append(pins, protocol.Pin{ID: row.ID, Text: row.Body})
	}
	return pins, nil
}

func (k *Kernel) pin(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[pinArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	id, err := AddPin(ctx, k.store.Q(), caller.ID, pinAuthorModel, args.Text, k.nowMS())
	if err != nil {
		return ToolResult{}, err
	}
	return structured(map[string]any{"id": id})
}

func (k *Kernel) unpin(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[unpinArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	removed, err := k.store.Q().RemovePin(ctx, storedb.RemovePinParams{AgentID: caller.ID, ID: args.ID, Now: k.nowMS()})
	if err != nil {
		return ToolResult{}, fmt.Errorf("remove pin: %w", err)
	}
	return structured(map[string]any{"removed": removed > 0})
}

func AddPin(ctx context.Context, q *storedb.Queries, agentID, author, text string, now int64) (int64, error) {
	body, err := domain.RequiredText(text, "text", 16_384)
	if err != nil {
		return 0, err
	}
	id, err := q.InsertPin(ctx, storedb.InsertPinParams{AgentID: agentID, Author: author, Body: body, Now: now})
	if err != nil {
		return 0, fmt.Errorf("insert pin: %w", err)
	}
	return id, nil
}

func UserPinAuthor() string { return pinAuthorUser }

func (k *Kernel) SendUserMessage(ctx context.Context, caller Caller, address, text string) error {
	if err := k.checkLease(ctx, caller); err != nil {
		return err
	}
	callerRow, err := k.agent(ctx, caller.AgentID)
	if err != nil {
		return err
	}
	target, err := k.agentByAddress(ctx, address)
	if err != nil {
		return err
	}
	// The root may message anyone. A child may steer only its own descendants;
	// in particular it must never inject a user-role message into the root.
	if callerRow.ID != k.rootID && (target.ID == callerRow.ID || !domain.IsAncestorPath(callerRow.Path, target.Path)) {
		return domain.Errorf(domain.CodeUnauthorized, "agent %q is not in your subtree", address)
	}
	return k.enqueue(ctx, target.ID, callerRow.ID, kindUser, []string{text})
}

func (k *Kernel) Interrupt(ctx context.Context, caller Caller, address string) error {
	if err := k.checkLease(ctx, caller); err != nil {
		return err
	}
	callerRow, err := k.agent(ctx, caller.AgentID)
	if err != nil {
		return err
	}
	target, err := k.agentByAddress(ctx, address)
	if err != nil {
		return err
	}
	if !domain.IsAncestorPath(callerRow.Path, target.Path) {
		return domain.Errorf(domain.CodeUnauthorized, "agent %q was not created under you", address)
	}
	k.abort(ctx, target.ID)
	return nil
}
