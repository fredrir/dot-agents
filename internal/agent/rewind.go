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

// TranscriptTruncator is an optional Host extension. Hosts that persist
// transcripts implement it so rewinding can delete the messages after a
// checkpoint as well. Agent.Host stays unchanged; hosts without it still rewind
// the in-memory transcript and report TranscriptTruncated=false.
type TranscriptTruncator interface {
	TruncateTranscript(ctx context.Context, session string, afterSeq int64) error
}

// RewindResult reports what one Rewind changed.
type RewindResult struct {
	// Index is the checkpoint the agent was rewound to; -1 means before all of
	// them or that RewindConversation was used instead.
	Index int
	// Checkpoints is the number of checkpoints undone. For a checkpoint that
	// belongs to a reply with several mutating calls it includes the selected
	// call and its earlier siblings, because that whole reply rewinds as a unit.
	Checkpoints int
	// Messages is the number of in-memory messages kept.
	Messages int
	// Restored lists files written back to their snapshot contents.
	Restored []string
	// Removed lists files deleted because they did not exist before the call.
	Removed []string
	// Skipped lists paths or markers that could not be undone, such as bash calls
	// and files that were too large to snapshot.
	Skipped []string
	// TranscriptTruncated reports that the Host implements TranscriptTruncator and
	// persisted rows were deleted.
	TranscriptTruncated bool
	// TranscriptSeq is the seq passed to TruncateTranscript: every row with a
	// greater seq was deleted. Agent assumes transcripts are 1-based and
	// contiguous, so it equals Messages.
	TranscriptSeq int64
}

// Rewind rewinds to the checkpoint at index. A checkpoint that belongs to an
// assistant reply with several mutating calls rewinds that reply as a unit: the
// selected call, its earlier siblings and every later checkpoint are undone. A
// checkpoint from a reply with one mutating call is kept; only later checkpoints
// are undone. Files are restored in reverse order in both cases.
//
// The transcript keeps only the messages before the assistant reply of the
// earliest undone call, so no tool call is left without its result. index -1
// rewinds before all checkpoints. Selecting the newest checkpoint of a
// single-action reply is a no-op; selecting any checkpoint of a reply with
// several actions undoes the whole reply.
//
// It refuses to run while a turn is active. RewindContext should be preferred
// when the caller can be cancelled, such as from a TUI.
func (a *Agent) Rewind(index int) (RewindResult, error) {
	return a.RewindContext(context.Background(), index)
}

// RewindConversation truncates the in-memory conversation to its first
// keepMessages messages without touching files or checkpoints. keepMessages is
// clamped to 0..len(Messages()). When the Host implements TranscriptTruncator,
// the persisted transcript is truncated to the same point.
//
// Truncating in the middle of a tool exchange can leave an assistant tool call
// without its result, which providers reject. Callers should pick a boundary
// returned by ConversationTargets (a human user turn or the end of the
// conversation).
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

// ConversationTargets lists message indexes that are safe boundaries for
// RewindConversation: every human user turn (typed input or user content such as
// attachments) plus the end of the conversation. Rewinding to target i removes
// that user turn and everything after it; the final target is a no-op. Tool
// calls and their results stay together at these boundaries.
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

// RewindContext is Rewind with a context for the optional transcript hook. It
// holds the agent lock while restoring files and truncating the transcript so a
// queued turn cannot start halfway through the rewind.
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

// rewindPlanLocked maps a checkpoint index to the first checkpoint that must be
// undone and the transcript boundary to keep. Checkpoints from one assistant
// reply share a MessageIndex. When that reply has several mutating calls they
// cannot be separated in the transcript, so the undo starts at the first of them
// and includes the selected checkpoint. A checkpoint from a single-action reply
// remains as the rewind point and only later checkpoints are undone.
//
// It must be called with a.mu held.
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
		// A lone action is a safe rewind point: keep it and undo what follows.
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

// truncateMessagesLocked clamps keep, drops the messages after it and recomputes
// usage. It also drops an active compaction when the kept messages end inside
// the summarized prefix, and invalidates the token cache. It must be called
// with a.mu held and reports whether a persisted compaction should be cleared.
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

// truncateTranscriptLocked deletes persisted rows after the kept messages. It
// must be called with a.mu held. Transcripts are 1-based and contiguous: the
// first in-memory message is seq 1, so keeping N messages keeps seqs 1..N and
// the truncation point is N. This is the one mapping Rewind and
// RewindConversation share.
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
