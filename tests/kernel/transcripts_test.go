package kernel_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
)

func raw(messages ...string) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(messages))
	for _, message := range messages {
		out = append(out, json.RawMessage(message))
	}
	return out
}

func TestTranscriptAppendsInOrderAndReadsIncrementally(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	last, err := h.kernel.AppendTranscript(ctx, h.root, "s1", raw(`{"role":"user","parts":[]}`, `{"role":"assistant","parts":[]}`))
	require.NoError(t, err)
	require.Equal(t, int64(2), last)
	last, err = h.kernel.AppendTranscript(ctx, h.root, "s1", raw(`{"role":"tool","parts":[]}`))
	require.NoError(t, err)
	require.Equal(t, int64(3), last)

	all, err := h.kernel.ReadTranscript(ctx, h.root, "s1", 0)
	require.NoError(t, err)
	require.Len(t, all, 3)
	require.JSONEq(t, `{"role":"tool","parts":[]}`, string(all[2].Message))
	tail, err := h.kernel.ReadTranscript(ctx, h.root, "s1", 2)
	require.NoError(t, err)
	require.Len(t, tail, 1)
	require.Equal(t, int64(3), tail[0].Seq)
}

func TestTranscriptRejectsMessagesWithoutRole(t *testing.T) {
	h := newHarness(t)
	_, err := h.kernel.AppendTranscript(context.Background(), h.root, "s1", raw(`{"parts":[]}`))
	require.Equal(t, domain.CodeInvalidArgument, domain.CodeOf(err))
}

func TestTranscriptNeedsACurrentLease(t *testing.T) {
	h := newHarness(t)
	stale := kernel.Caller{AgentID: h.root.AgentID, Epoch: h.root.Epoch - 1}
	_, err := h.kernel.AppendTranscript(context.Background(), stale, "s1", raw(`{"role":"user","parts":[]}`))
	require.Error(t, err)
	_, err = h.kernel.ReadTranscript(context.Background(), stale, "s1", 0)
	require.Error(t, err)
}
