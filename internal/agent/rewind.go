package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
	// Index is the checkpoint the agent was rewound to; -1 means before all of them.
	Index int
	// Checkpoints is the number of checkpoints undone.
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

// Rewind undoes every checkpoint after index, restoring files in reverse order
// and truncating the in-memory transcript to the message count captured for the
// first undone checkpoint. index -1 rewinds before all checkpoints; index
// len(Checkpoints())-1 is a no-op.
//
// It refuses to run while a turn is active. RewindContext should be preferred
// when the caller can be cancelled, such as from a TUI.
func (a *Agent) Rewind(index int) (RewindResult, error) {
	return a.RewindContext(context.Background(), index)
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
	if index == total-1 {
		return RewindResult{Index: index, Messages: len(a.messages)}, nil
	}
	undone := slices.Clone(a.checkpoints[index+1:])
	a.checkpoints = a.checkpoints[:index+1]
	a.recountSnapshotsLocked()
	keep := undone[0].MessageIndex
	if keep < 0 || keep > len(a.messages) {
		keep = len(a.messages)
	}
	a.messages = slices.Clone(a.messages[:keep])
	a.usage = lastUsage(a.messages)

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
	if truncator, ok := a.host.(TranscriptTruncator); ok && a.host != nil {
		afterSeq := int64(keep)
		if err := truncator.TruncateTranscript(ctx, a.session, afterSeq); err != nil {
			failures = append(failures, fmt.Errorf("truncate transcript: %w", err))
		} else {
			result.TranscriptTruncated = true
			result.TranscriptSeq = afterSeq
		}
	}
	return result, errors.Join(failures...)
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
