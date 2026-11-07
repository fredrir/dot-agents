package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/fredrir/dot-agents/internal/llm"
)

type TranscriptTruncator interface {
	TruncateTranscript(ctx context.Context, session string, afterSeq int64) error
}

type RewindResult struct {
	Index int
	Checkpoints int
	Messages int
	Restored []string
	Removed []string
	Skipped []string
	TranscriptTruncated bool
	TranscriptSeq int64
}

func (a *Agent) Rewind(index int) (RewindResult, error) {
	return a.RewindContext(context.Background(), index)
}

func (a *Agent) RewindConversation(ctx context.Context, keepMessages int) (RewindResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running {
		return RewindResult{}, errors.New("agent is running; abort or wait before rewinding")
	}
	keep, dropped := a.truncateMessagesLocked(keepMessages)
	result := RewindResult{Index: -1, Messages: keep}
	truncated, afterSeq, err := a.truncateTranscriptLocked(ctx, keep)
	if err != nil {
		return result, err
	}
	if dropped {
		if err := a.clearPersistedCompaction(ctx); err != nil {
			return result, err
		}
	}
	result.TranscriptTruncated, result.TranscriptSeq = truncated, afterSeq
	return result, nil
}

func (a *Agent) ConversationTargets() []int {
	a.mu.Lock()
	defer a.mu.Unlock()
	targets := make([]int, 0, 8)
	for i, message := range a.messages {
		if message.Role == llm.RoleUser && (message.Origin == llm.OriginTyped || message.Origin == llm.OriginUser) {
			targets = append(targets, i)
		}
	}
	return append(targets, len(a.messages))
}

func (a *Agent) RewindContext(ctx context.Context, index int) (RewindResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running {
		return RewindResult{}, errors.New("agent is running; abort or wait before rewinding")
	}
	total := len(a.checkpoints)
	if index < -1 || index >= total {
		return RewindResult{}, fmt.Errorf("checkpoint %d out of range (-1..%d)", index, total-1)
	}
	start, keep, noop := a.rewindPlanLocked(index)
	if noop {
		return RewindResult{Index: index, Messages: len(a.messages)}, nil
	}
	undone := slices.Clone(a.checkpoints[start:])
	a.checkpoints = a.checkpoints[:start]
	a.recountSnapshotsLocked()
	keep, dropped := a.truncateMessagesLocked(keep)

	result := RewindResult{Index: index, Checkpoints: len(undone), Messages: keep}
	var failures []error
	for i := len(undone) - 1; i >= 0; i-- {
		cp := undone[i]
		if cp.snapshot == nil {
			result.Skipped = appendUnique(result.Skipped, skipLabel(cp.Checkpoint))
			continue
		}
		if err := restoreSnapshot(cp.snapshot); err != nil {
			failures = append(failures, err)
			result.Skipped = appendUnique(result.Skipped, cp.Path)
			continue
		}
		if cp.snapshot.existed {
			result.Restored = appendUnique(result.Restored, cp.Path)
		} else {
			result.Removed = appendUnique(result.Removed, cp.Path)
		}
	}
	truncated, seq, err := a.truncateTranscriptLocked(ctx, keep)
	switch {
	case err != nil:
		failures = append(failures, err)
	case truncated:
		result.TranscriptTruncated = true
		result.TranscriptSeq = seq
	}
	if dropped {
		if err := a.clearPersistedCompaction(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	return result, errors.Join(failures...)
}

func (a *Agent) rewindPlanLocked(index int) (start, keep int, noop bool) {
	total := len(a.checkpoints)
	if total == 0 {
		return 0, len(a.messages), true
	}
	if index < 0 {
		keep = a.checkpoints[0].MessageIndex
		for _, cp := range a.checkpoints[1:] {
			keep = min(keep, cp.MessageIndex)
		}
		return 0, keep, false
	}

	boundary := a.checkpoints[index].MessageIndex
	groupStart, groupEnd := index, index+1
	for groupStart > 0 && a.checkpoints[groupStart-1].MessageIndex == boundary {
		groupStart--
	}
	for groupEnd < total && a.checkpoints[groupEnd].MessageIndex == boundary {
		groupEnd++
	}

	if groupEnd-groupStart > 1 {
		start = groupStart
	} else {
		if index == total-1 {
			return index, len(a.messages), true
		}
		start = index + 1
	}

	keep = a.checkpoints[start].MessageIndex
	for _, cp := range a.checkpoints[start+1:] {
		keep = min(keep, cp.MessageIndex)
	}
	return start, keep, false
}

func (a *Agent) truncateMessagesLocked(keep int) (int, bool) {
	if keep < 0 {
		keep = 0
	}
	if keep > len(a.messages) {
		keep = len(a.messages)
	}
	dropped := false
	if a.compaction != nil && keep <= a.compaction.at {
		a.compaction = nil
		a.usageIndex = -1
		a.contextGen++
		dropped = true
	}
	a.messages = slices.Clone(a.messages[:keep])
	a.usage = lastUsage(a.messages)
	a.tokenRef = ""
	a.tokenTokens = nil
	a.tokenPrefix = []int64{0}
	return keep, dropped
}

func (a *Agent) truncateTranscriptLocked(ctx context.Context, keep int) (bool, int64, error) {
	truncator, ok := a.host.(TranscriptTruncator)
	if !ok || a.host == nil {
		return false, 0, nil
	}
	afterSeq := int64(keep)
	if err := truncator.TruncateTranscript(ctx, a.session, afterSeq); err != nil {
		return false, afterSeq, fmt.Errorf("truncate transcript: %w", err)
	}
	return true, afterSeq, nil
}

func restoreSnapshot(snapshot *fileSnapshot) error {
	if !snapshot.existed {
		if err := os.Remove(snapshot.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", snapshot.path, err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(snapshot.path), 0o755); err != nil {
		return fmt.Errorf("restore %s: %w", snapshot.path, err)
	}
	mode := snapshot.mode.Perm()
	if mode == 0 {
		mode = 0o644
	}
	if err := os.WriteFile(snapshot.path, snapshot.content, mode); err != nil {
		return fmt.Errorf("restore %s: %w", snapshot.path, err)
	}
	return nil
}

func skipLabel(cp Checkpoint) string {
	switch {
	case cp.Path != "":
		return cp.Path
	case cp.Detail != "":
		return cp.Tool + ": " + cp.Detail
	default:
		return cp.Tool
	}
}

func appendUnique(list []string, value string) []string {
	if value == "" || slices.Contains(list, value) {
		return list
	}
	return append(list, value)
}
