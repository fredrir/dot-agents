package bench_test

// Context governor benchmarks for the agent compaction drop. ContextEstimate is
// O(1) after the first call because per-message character counts and prefix
// sums are cached; a cold estimate walks the 1,000-message history once.
// Compact measures boundary selection plus the summary request round-trip using
// an in-process fake provider (no network).

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

type benchCompactProvider struct{}

func (benchCompactProvider) Stream(_ context.Context, req llm.Request) iter.Seq[llm.Event] {
	return func(yield func(llm.Event) bool) {
		builder := llm.NewBuilder(req.Model, yield)
		builder.Payload([]byte(`{}`))
		builder.Text("summary", strings.Repeat("A concise summary of the older conversation. ", 20))
		builder.Finish(llm.StopEnd, &llm.Usage{Input: 1000, Output: 50}, nil)
	}
}

type benchCompactModels struct{}

func (benchCompactModels) Resolve(string) (llm.Model, error) {
	return llm.Model{
		Ref: "bench/model", ID: "model", Name: "Compact Model",
		Provider: benchCompactProvider{}, ContextWindow: 128_000, MaxTokens: 4096,
	}, nil
}

// benchCompactHistory builds 1,000 messages large enough that the governor has
// an older prefix to summarize (about 100k tokens at chars/4).
func benchCompactHistory() []llm.Message {
	messages := make([]llm.Message, 0, 1000)
	for i := 0; i < 1000; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		text := fmt.Sprintf("message %d: %s", i,
			strings.Repeat("the quick brown fox jumps over the lazy dog and reviews the diff; ", 6))
		messages = append(messages, llm.Message{
			Role: role, Parts: []llm.Part{{Kind: llm.PartText, Text: text}},
		})
	}
	return messages
}

func benchCompactAgent(tb testing.TB) *agent.Agent {
	tb.Helper()
	host := newBenchHost()
	host.transcripts["compact-session"] = benchCompactHistory()
	a, err := agent.New(context.Background(), agent.Options{
		Host: host, Models: benchCompactModels{}, Model: "bench/model",
		Session: "compact-session", Cwd: "/work/project", Root: true,
		Attachment: agent.Attachment{Name: "lead"}, ReadOnlyWorkers: 1,
	})
	if err != nil {
		tb.Fatal(err)
	}
	return a
}

// BenchmarkAgentContextEstimate1000 measures the cold (first) estimate and the
// warm O(1) estimate over a 1,000-message history.
func BenchmarkAgentContextEstimate1000(b *testing.B) {
	b.Run("cold", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			a := benchCompactAgent(b)
			estimate := a.ContextEstimate()
			if estimate.Tokens <= 0 {
				b.Fatal("empty estimate")
			}
			benchSinkInt = int(estimate.Tokens)
		}
	})
	b.Run("warm", func(b *testing.B) {
		a := benchCompactAgent(b)
		if estimate := a.ContextEstimate(); estimate.Tokens <= 0 {
			b.Fatal("empty estimate")
		}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			estimate := a.ContextEstimate()
			benchSinkInt = int(estimate.Tokens)
		}
	})
}

// BenchmarkAgentCompact1000 forces one compaction and undoes it per operation,
// so each iteration measures the selection boundary, the summary request and
// applying the result over the full history.
func BenchmarkAgentCompact1000(b *testing.B) {
	a := benchCompactAgent(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		info, err := a.Compact(ctx)
		if err != nil {
			if errors.Is(err, agent.ErrNothingToCompact) {
				b.Skip("history has no older prefix to compact")
			}
			b.Fatal(err)
		}
		if info.Summarized <= 0 {
			b.Fatalf("compacted %d messages", info.Summarized)
		}
		if _, err := a.UndoCompaction(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
