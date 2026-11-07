package agent_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tools"
)

const compactionMarker = "COMPACTION-MARKER"

type compactionHost struct {
	*host
	mu      sync.Mutex
	records []agent.CompactionRecord
}

func (h *compactionHost) SaveCompaction(_ context.Context, _ string, record agent.CompactionRecord) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, record)
	return nil
}

func (h *compactionHost) LoadCompaction(_ context.Context, _ string) (agent.CompactionRecord, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.records) == 0 {
		return agent.CompactionRecord{}, false, nil
	}
	return h.records[len(h.records)-1], true, nil
}

func (h *compactionHost) UndoCompaction(_ context.Context, _ string) (agent.CompactionRecord, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.records) == 0 {
		return agent.CompactionRecord{}, false, nil
	}
	h.records = h.records[:len(h.records)-1]
	if len(h.records) == 0 {
		return agent.CompactionRecord{}, false, nil
	}
	return h.records[len(h.records)-1], true, nil
}

func (h *compactionHost) ClearCompactions(context.Context, string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = nil
	return nil
}

func (h *compactionHost) RecordCompaction(context.Context, int64, string, string) (string, error) {
	return compactionMarker, nil
}

func (h *compactionHost) saved() []agent.CompactionRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]agent.CompactionRecord(nil), h.records...)
}

type compactionRig struct {
	host     *compactionHost
	provider *provider
	events   *recorder
	agent    *agent.Agent
}

func launchCompaction(t *testing.T, history []llm.Message, window int64, configure func(*agent.Options), steps ...step) *compactionRig {
	t.Helper()
	base := newHost()
	base.transcripts["session"] = append([]llm.Message(nil), history...)
	r := &compactionRig{
		host: &compactionHost{host: base}, provider: &provider{steps: steps, window: window}, events: &recorder{},
	}
	opts := agent.Options{
		Host: r.host, Models: catalog{r.provider}, Session: "session", Cwd: t.TempDir(), Root: false,
		Attachment: agent.Attachment{Name: "lead", Identity: "You are the root agent."},
		Tools:      []tools.Tool{echo{}}, Thinking: "high", Observer: r.events.observe, Mode: agent.ModeAuto,
	}
	if configure != nil {
		configure(&opts)
	}
	a, err := agent.New(context.Background(), opts)
	require.NoError(t, err)
	r.agent = a
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})
	return r
}

func (r *compactionRig) submit(text string) { r.agent.Submit(llm.UserText(llm.OriginTyped, "", text)) }

func (r *compactionRig) settled(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		r.events.mu.Lock()
		defer r.events.mu.Unlock()
		count := 0
		for _, event := range r.events.events {
			if event.Kind == agent.EventSettled {
				count++
			}
		}
		return count >= 1 && !r.agent.Status().Running
	}, waitFor, tick)
}

func repeat(chars int) string { return strings.Repeat("x", chars) }

func chatTurn(user, reply string) []llm.Message {
	return []llm.Message{
		llm.UserText(llm.OriginTyped, "", user),
		{Role: llm.RoleAssistant, Model: ref, StopReason: llm.StopEnd, Parts: []llm.Part{{Kind: llm.PartText, Text: reply}}},
	}
}

func manyTurns(turns int, chars int) []llm.Message {
	history := make([]llm.Message, 0, turns*2)
	for range turns {
		history = append(history, chatTurn(repeat(chars), "acknowledged "+repeat(chars/2))...)
	}
	return history
}

func summaryReply() step {
	return step{text: "## Goal\nfinish the task\n\n## Progress\n### Done\n- work\n\n## Next Steps\n- continue"}
}

func TestContextEstimateIncludesSystemToolsAndReserve(t *testing.T) {
	history := chatTurn("hello", "hi")
	r := launchCompaction(t, history, 100_000, nil)

	estimate := r.agent.ContextEstimate()
	require.Equal(t, agent.ContextSourceChars, estimate.Source)
	require.Equal(t, int64(100_000), estimate.Window)
	require.Equal(t, int64(16_000), estimate.Reserve, "reserve is max(16k, window/10)")
	require.Equal(t, int64(84_000), estimate.Limit)
	require.Positive(t, estimate.System)
	require.Positive(t, estimate.Tools)
	require.Positive(t, estimate.Messages)
	require.Equal(t, estimate.System+estimate.Tools+estimate.Messages, estimate.Tokens)
	require.False(t, estimate.Triggered())
	require.False(t, estimate.Compacted)

	status := r.agent.Status()
	require.Equal(t, estimate.Window, status.Context.Window)
	require.Equal(t, estimate.Tokens, status.Context.Tokens)
}

func TestContextEstimateUsesProviderUsageWhenAvailable(t *testing.T) {
	usage := llm.Usage{Input: 40_000, Output: 1_000, CacheRead: 0, CacheWrite: 0}
	history := []llm.Message{
		llm.UserText(llm.OriginTyped, "", "question"),
		{
			Role: llm.RoleAssistant, Model: ref, StopReason: llm.StopEnd, Usage: &usage,
			Parts: []llm.Part{{Kind: llm.PartText, Text: "answer"}},
		},
	}
	r := launchCompaction(t, history, 100_000, nil)
	estimate := r.agent.ContextEstimate()
	require.Equal(t, agent.ContextSourceUsage, estimate.Source)
	require.Equal(t, int64(41_000), estimate.Tokens)

	other := []llm.Message{
		llm.UserText(llm.OriginTyped, "", "question"),
		{
			Role: llm.RoleAssistant, Model: "other/model", StopReason: llm.StopEnd, Usage: &usage,
			Parts: []llm.Part{{Kind: llm.PartText, Text: "answer"}},
		},
	}
	foreign := launchCompaction(t, other, 100_000, nil)
	require.Equal(t, agent.ContextSourceChars, foreign.agent.ContextEstimate().Source,
		"usage from another model cannot describe this request")
}

func TestAutoCompactionSummarizesAndKeepsUserBoundary(t *testing.T) {
	history := manyTurns(14, 2_000)
	r := launchCompaction(t, history, 12_000, func(opts *agent.Options) {
		opts.ReserveTokens = 2_000
		opts.KeepTokens = 1_200
	}, summaryReply(), step{text: "continued"})
	r.submit(repeat(2_000))
	r.settled(t)

	require.Equal(t, 2, r.provider.count(), "one summary request plus the real request")
	summaryRequest := r.provider.request(0)
	actual := r.provider.request(1)
	require.Equal(t, actual.System, summaryRequest.System, "summary reuses the same system prompt for cacheability")
	require.Equal(t, actual.Tools, summaryRequest.Tools, "summary reuses the same tool specs")
	require.LessOrEqual(t, summaryRequest.MaxTokens, int64(2_048))
	require.Contains(t, summaryRequest.Messages[len(summaryRequest.Messages)-1].Text(), "You are compacting")
	require.Contains(t, summaryRequest.Messages[len(summaryRequest.Messages)-1].Text(), "## Goal")
	require.Empty(t, r.host.toolCalls(), "compaction never executes tools")

	require.NotEmpty(t, actual.Messages)
	require.Equal(t, llm.OriginCompaction, actual.Messages[0].Origin)
	require.Contains(t, actual.Messages[0].Text(), compactionMarker)
	require.Contains(t, actual.Messages[0].Text(), "## Goal")
	require.Equal(t, llm.RoleUser, actual.Messages[1].Role, "the kept transcript starts at a user turn")
	require.True(t, actual.Messages[1].Origin == llm.OriginTyped || actual.Messages[1].Origin == llm.OriginUser)
	require.Equal(t, repeat(2_000), actual.Messages[len(actual.Messages)-1].Text())

	require.Len(t, r.agent.Messages(), len(history)+2, "summary is a view, not a transcript row")
	require.Equal(t, repeat(2_000), r.agent.Messages()[0].Text(), "full history is preserved for display and rewind")

	event, ok := r.events.find(agent.EventCompacted)
	require.True(t, ok)
	require.Greater(t, event.Before, event.After)
	require.Contains(t, event.Summary, "## Goal")
	require.Positive(t, event.Messages)
	info, ok := r.agent.Compaction()
	require.True(t, ok)
	require.Equal(t, event.Summary, info.Summary)
	require.Greater(t, info.FirstKeptSeq, int64(1))
	require.True(t, r.agent.ContextEstimate().Compacted)
}

func TestCompactionNeverSplitsToolCallAndResult(t *testing.T) {
	history := make([]llm.Message, 0, 32)
	for i := range 10 {
		id := "call-" + string(rune('a'+i))
		history = append(history,
			llm.UserText(llm.OriginTyped, "", "task "+repeat(1_500)),
			llm.Message{Role: llm.RoleAssistant, Model: ref, StopReason: llm.StopToolUse, Parts: []llm.Part{
				{Kind: llm.PartText, Text: "working"},
				{Kind: llm.PartToolCall, ID: id, Name: "echo", Arguments: `{"value":"` + repeat(800) + `"}`},
			}},
			llm.ToolResult(llm.Part{ID: id, Name: "echo"}, repeat(2_000), "result", false),
			llm.Message{
				Role: llm.RoleAssistant, Model: ref, StopReason: llm.StopEnd,
				Parts: []llm.Part{{Kind: llm.PartText, Text: repeat(1_500)}},
			},
		)
	}
	r := launchCompaction(t, history, 20_000, func(opts *agent.Options) {
		opts.ReserveTokens = 10_000
		opts.KeepTokens = 3_000
	}, summaryReply(), step{text: "done"})
	r.submit(repeat(1_500))
	r.settled(t)

	require.Equal(t, 2, r.provider.count())
	messages := r.provider.request(1).Messages
	require.Equal(t, llm.OriginCompaction, messages[0].Origin)
	kept := messages[1:]
	require.NotEmpty(t, kept)
	require.NotEqual(t, llm.RoleTool, kept[0].Role, "kept range must not start with an orphan tool result")
	seenCalls := map[string]bool{}
	for _, message := range kept {
		for _, part := range message.Parts {
			switch part.Kind {
			case llm.PartToolCall:
				seenCalls[part.ID] = true
			case llm.PartToolResult:
				require.True(t, seenCalls[part.ID], "tool result %s kept before its call", part.ID)
			default:
				// Text, thinking and image parts carry no call bookkeeping.
			}
		}
	}
	calls := map[string]bool{}
	for _, message := range kept {
		for _, part := range message.ToolCalls() {
			calls[part.ID] = true
		}
	}
	results := map[string]bool{}
	for _, message := range kept {
		for _, part := range message.Parts {
			if part.Kind == llm.PartToolResult {
				results[part.ID] = true
			}
		}
	}
	for id := range calls {
		require.True(t, results[id], "kept tool call %s has its result", id)
	}
}

func TestCompactionSplitsAnOversizedTurnAtASafeTail(t *testing.T) {
	huge := "GOAL-MARKER " + repeat(120_000)
	history := manyTurns(6, 3_000)
	history = append(history,
		llm.UserText(llm.OriginTyped, "", huge),
		llm.Message{Role: llm.RoleAssistant, Model: ref, StopReason: llm.StopToolUse, Parts: []llm.Part{
			{Kind: llm.PartToolCall, ID: "big", Name: "echo", Arguments: `{}`},
		}},
		llm.ToolResult(llm.Part{ID: "big", Name: "echo"}, repeat(10_000), "big", false),
		llm.Message{
			Role: llm.RoleAssistant, Model: ref, StopReason: llm.StopEnd,
			Parts: []llm.Part{{Kind: llm.PartText, Text: "tail answer"}},
		},
	)
	r := launchCompaction(t, history, 50_000, func(opts *agent.Options) {
		opts.ReserveTokens = 12_000
		opts.KeepTokens = 1_000
	}, summaryReply(), step{text: "done"})
	info, err := r.agent.Compact(context.Background())
	require.NoError(t, err)
	require.Equal(t, llm.RoleAssistant, r.agent.Messages()[info.FirstKept].Role,
		"an oversized turn keeps an assistant tail, never an orphan result")
	require.Equal(t, "tail answer", r.agent.Messages()[info.FirstKept].Text())

	r.submit("next")
	r.settled(t)
	require.Equal(t, 2, r.provider.count())
	summaryRequest := r.provider.request(0)
	require.True(t, containsText(summaryRequest.Messages, huge), "the huge user goal is summarized")
	actual := r.provider.request(1).Messages
	require.Equal(t, llm.OriginCompaction, actual[0].Origin)
	require.Equal(t, llm.RoleAssistant, actual[1].Role)
	require.NotEqual(t, llm.PartToolResult, actual[1].Parts[0].Kind)
	require.Equal(t, "tail answer", actual[1].Text())
}

func TestNoCompactionBelowThresholdOrWithTooFewMessages(t *testing.T) {
	t.Run("below threshold", func(t *testing.T) {
		r := launchCompaction(t, manyTurns(2, 200), 100_000, nil, step{text: "ok"})
		r.submit("hello")
		r.settled(t)
		require.Equal(t, 1, r.provider.count())
		_, ok := r.events.find(agent.EventCompacted)
		require.False(t, ok)
		require.Equal(t, llm.OriginTyped, r.provider.request(0).Messages[0].Origin)
	})

	t.Run("too few messages", func(t *testing.T) {
		r := launchCompaction(t, chatTurn(repeat(20_000), repeat(20_000)), 5_000, func(opts *agent.Options) {
			opts.ReserveTokens = 2_000
		}, step{text: "ok"})
		r.submit("more")
		r.settled(t)
		require.Equal(t, 1, r.provider.count())
		_, ok := r.events.find(agent.EventCompacted)
		require.False(t, ok)
		require.Equal(t, llm.RoleUser, r.provider.request(0).Messages[0].Role)
	})
}

func TestZeroContextWindowFallsBackToConfiguredDefault(t *testing.T) {
	history := chatTurn("hello", "hi")
	r := launchCompaction(t, history, 0, nil)
	require.Equal(t, int64(128_000), r.agent.ContextEstimate().Window)

	configured := launchCompaction(t, history, 0, func(opts *agent.Options) { opts.ContextWindow = 32_000 })
	require.Equal(t, int64(32_000), configured.agent.ContextEstimate().Window)
}

func TestContextOverflowCompactsOnceAndRetries(t *testing.T) {
	history := manyTurns(4, 800)
	r := launchCompaction(t, history, 1_000_000, nil,
		step{err: "400 context_length_exceeded: maximum context length is 8192 tokens"},
		summaryReply(),
		step{text: "recovered"})
	r.submit("go on")
	r.settled(t)

	require.Equal(t, 3, r.provider.count(), "failed request, summary, then one retry")
	require.Contains(t, r.provider.request(1).Messages[len(r.provider.request(1).Messages)-1].Text(), "You are compacting")
	retry := r.provider.request(2).Messages
	require.Equal(t, llm.OriginCompaction, retry[0].Origin)
	last := r.agent.Messages()[len(r.agent.Messages())-1]
	require.Equal(t, llm.StopEnd, last.StopReason)
	require.Equal(t, "recovered", last.Text())
	_, ok := r.events.find(agent.EventCompacted)
	require.True(t, ok)
}

func TestContextOverflowFailsClearlyAfterOneRetry(t *testing.T) {
	history := manyTurns(4, 800)
	r := launchCompaction(t, history, 1_000_000, nil,
		step{err: "context_length_exceeded: maximum context length is 8192 tokens"},
		summaryReply(),
		step{err: "context_length_exceeded: still too many tokens"})
	r.submit("go on")
	r.settled(t)

	require.Equal(t, 3, r.provider.count(), "overflow recovery must not loop")
	last := r.agent.Messages()[len(r.agent.Messages())-1]
	require.Equal(t, llm.StopError, last.StopReason)
	require.Contains(t, last.Error, "after automatic compaction")
	require.Contains(t, last.Error, "start a new conversation")
}

func TestCompactionPersistsResumesAndUndoes(t *testing.T) {
	history := manyTurns(14, 2_000)
	first := launchCompaction(t, history, 12_000, func(opts *agent.Options) {
		opts.ReserveTokens = 2_000
		opts.KeepTokens = 1_200
	}, summaryReply(), step{text: "first"})
	first.submit(repeat(2_000))
	first.settled(t)
	saved := first.host.saved()
	require.Len(t, saved, 1)
	require.Contains(t, saved[0].Summary, "## Goal")
	require.Equal(t, compactionMarker, saved[0].Marker)
	require.Greater(t, saved[0].FirstKeptSeq, int64(1))
	require.Equal(t, int64(len(history)+1), saved[0].Messages)

	// A fresh agent over the same transcript reloads the persisted boundary and
	// sends the summary plus kept messages without summarizing again.
	base := newHost()
	base.transcripts["session"] = append([]llm.Message(nil), first.host.transcript("session")...)
	host := &compactionHost{host: base, records: saved}
	provider := &provider{window: 1_000_000, steps: []step{{text: "resumed"}, {text: "after undo"}}}
	a, err := agent.New(context.Background(), agent.Options{
		Host: host, Models: catalog{provider}, Session: "session", Cwd: t.TempDir(), Root: false,
		Attachment: agent.Attachment{Name: "lead"}, Tools: []tools.Tool{echo{}}, Thinking: "high",
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})

	info, ok := a.Compaction()
	require.True(t, ok)
	require.Equal(t, saved[0].Summary, info.Summary)
	a.Submit(llm.UserText(llm.OriginTyped, "", "resume"))
	require.Eventually(t, func() bool { return provider.count() == 1 && !a.Status().Running }, waitFor, tick)
	require.Equal(t, llm.OriginCompaction, provider.request(0).Messages[0].Origin)
	require.Contains(t, provider.request(0).Messages[0].Text(), compactionMarker)

	undone, err := a.UndoCompaction(context.Background())
	require.NoError(t, err)
	require.True(t, undone)
	_, ok = a.Compaction()
	require.False(t, ok)
	require.Empty(t, host.saved())

	a.Submit(llm.UserText(llm.OriginTyped, "", "full again"))
	require.Eventually(t, func() bool { return provider.count() == 2 && !a.Status().Running }, waitFor, tick)
	full := provider.request(1).Messages
	require.NotEqual(t, llm.OriginCompaction, full[0].Origin, "undo restores the full transcript view")
}

func TestAbortDuringCompactionIsSafe(t *testing.T) {
	block := make(chan struct{})
	history := manyTurns(14, 2_000)
	r := launchCompaction(t, history, 12_000, func(opts *agent.Options) {
		opts.ReserveTokens = 2_000
		opts.KeepTokens = 1_200
	}, step{block: block})
	r.submit("go")
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)
	r.agent.Abort()
	r.settled(t)

	_, ok := r.events.find(agent.EventCompacted)
	require.False(t, ok)
	_, ok = r.agent.Compaction()
	require.False(t, ok)
	require.Len(t, r.agent.Messages(), len(history)+1, "no partial summary or reply is committed")
	settled, _ := r.events.find(agent.EventSettled)
	require.True(t, settled.Aborted)
}

func containsText(messages []llm.Message, text string) bool {
	for _, message := range messages {
		if strings.Contains(message.Text(), text) {
			return true
		}
	}
	return false
}
