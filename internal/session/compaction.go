package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/store"
)

// transcriptHost implements the optional agent.CompactionStore hook so the
// standalone root persists summary boundaries next to the append-only
// transcript. Children use client.Member, which has no store; they compact in
// memory and rebuild from the full transcript after a restart.
var _ agent.CompactionStore = transcriptHost{}

func (h transcriptHost) SaveCompaction(ctx context.Context, session string, record agent.CompactionRecord) error {
	if h.store == nil {
		return errors.New("compaction store is not available")
	}
	_, err := h.store.SaveCompaction(ctx, session, store.Compaction{
		Summary: record.Summary, Marker: record.Marker, FirstKeptSeq: record.FirstKeptSeq,
		FirstKeptTime: record.FirstKeptTime, TokensBefore: record.TokensBefore,
		Messages: record.Messages, CreatedAt: record.CreatedAt,
	})
	if err != nil {
		return fmt.Errorf("save compaction: %w", err)
	}
	return nil
}

func (h transcriptHost) LoadCompaction(ctx context.Context, session string) (agent.CompactionRecord, bool, error) {
	if h.store == nil {
		return agent.CompactionRecord{}, false, nil
	}
	record, found, err := h.store.LoadCompaction(ctx, session)
	if err != nil {
		return agent.CompactionRecord{}, false, fmt.Errorf("load compaction: %w", err)
	}
	if !found {
		return agent.CompactionRecord{}, false, nil
	}
	return agent.CompactionRecord{
		Summary: record.Summary, Marker: record.Marker, FirstKeptSeq: record.FirstKeptSeq,
		FirstKeptTime: record.FirstKeptTime, TokensBefore: record.TokensBefore,
		Messages: record.Messages, CreatedAt: record.CreatedAt,
	}, true, nil
}

func (h transcriptHost) UndoCompaction(ctx context.Context, session string) (agent.CompactionRecord, bool, error) {
	if h.store == nil {
		return agent.CompactionRecord{}, false, nil
	}
	record, found, err := h.store.UndoCompaction(ctx, session)
	if err != nil {
		return agent.CompactionRecord{}, false, fmt.Errorf("undo compaction: %w", err)
	}
	if !found {
		return agent.CompactionRecord{}, false, nil
	}
	return agent.CompactionRecord{
		Summary: record.Summary, Marker: record.Marker, FirstKeptSeq: record.FirstKeptSeq,
		FirstKeptTime: record.FirstKeptTime, TokensBefore: record.TokensBefore,
		Messages: record.Messages, CreatedAt: record.CreatedAt,
	}, true, nil
}

func (h transcriptHost) ClearCompactions(ctx context.Context, session string) error {
	if h.store == nil {
		return nil
	}
	if err := h.store.ClearCompactions(ctx, session); err != nil {
		return fmt.Errorf("clear compactions: %w", err)
	}
	return nil
}
