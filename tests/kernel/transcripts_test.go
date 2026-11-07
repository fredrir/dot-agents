package kernel_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/tests/fakes"
)

func raw(messages ...string) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(messages))
	for _, message := range messages {
		out = append(out, json.RawMessage(message))
	}
	return out
}

func messageJSON(role llm.Role, origin llm.Origin, parts ...llm.Part) string {
	encoded, err := json.Marshal(llm.Message{Role: role, Origin: origin, Parts: parts})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func userJSON(origin llm.Origin, text string) string {
	return messageJSON(llm.RoleUser, origin, llm.Part{Kind: llm.PartText, Text: text})
}

func assistantJSON(parts ...llm.Part) string {
	return messageJSON(llm.RoleAssistant, llm.OriginTyped, parts...)
}

func teamMetadata(t *testing.T, h *harness) storedb.Team {
	t.Helper()
	row, err := h.db.Q().GetTeam(context.Background(), team)
	require.NoError(t, err)
	return row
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

func TestTranscriptDerivesNameAndPreviewFromFirstHumanMessage(t *testing.T) {
	h := newHarness(t)
	_, err := h.kernel.AppendTranscript(context.Background(), h.root, team, raw(
		userJSON(llm.OriginIdentity, "You are a helpful agent"),
		userJSON(llm.OriginTask, "machine task"),
		userJSON(llm.OriginNotice, "machine notice"),
		userJSON(llm.OriginTyped, "  Plan the **rollout** for `api`  \n\nSecond line"),
	))
	require.NoError(t, err)
	row := teamMetadata(t, h)
	require.Equal(t, "Plan the rollout for api", row.Name)
	require.Equal(t, "Plan the rollout for api Second line", row.Summary)

	// A later human message neither renames the session nor resets the preview.
	_, err = h.kernel.AppendTranscript(context.Background(), h.root, team, raw(userJSON(llm.OriginTyped, "A completely different question")))
	require.NoError(t, err)
	row = teamMetadata(t, h)
	require.Equal(t, "Plan the rollout for api", row.Name)
	require.Equal(t, "Plan the rollout for api Second line", row.Summary)
}

func TestTranscriptNamingRules(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		wantName    string
		wantSummary string
	}{
		{"first line", "First line\nsecond line", "First line", "First line second line"},
		{"whitespace", "  hello   world  ", "hello world", "hello world"},
		{"markdown", "## **Deploy** the `api` [service](https://example.com)", "Deploy the api service", "Deploy the api service"},
		{"code fence", "```sh\ngit status --short\n```", "git status --short", "git status --short"},
		{"only a fence", "```\n\n```", "Untitled", ""},
		{"special characters", "<build> & \"deploy\" v1", "<build> & \"deploy\" v1", "<build> & \"deploy\" v1"},
		{"underscores in identifiers", "inspect internal_kernel_transcripts.go", "inspect internal_kernel_transcripts.go", "inspect internal_kernel_transcripts.go"},
		{"hashtag is not a heading", "#hashtag stays put", "#hashtag stays put", "#hashtag stays put"},
		{"unicode", "🦊 Café planning", "🦊 Café planning", "🦊 Café planning"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.kernel.AppendTranscript(context.Background(), h.root, team, raw(userJSON(llm.OriginTyped, tc.text)))
			require.NoError(t, err)
			row := teamMetadata(t, h)
			require.Equal(t, tc.wantName, row.Name)
			require.Equal(t, tc.wantSummary, row.Summary)
		})
	}
}

func TestTranscriptCapsLongNameAndPreviewAtWordBoundaries(t *testing.T) {
	h := newHarness(t)
	text := strings.Repeat("alpha ", 40) + "\n" + strings.Repeat("beta ", 40)
	_, err := h.kernel.AppendTranscript(context.Background(), h.root, team, raw(userJSON(llm.OriginTyped, text)))
	require.NoError(t, err)
	row := teamMetadata(t, h)
	require.LessOrEqual(t, utf8.RuneCountInString(row.Name), 50)
	require.LessOrEqual(t, utf8.RuneCountInString(row.Summary), 120)
	require.NotContains(t, row.Name, "\n")
	require.NotContains(t, row.Summary, "\n")
	for _, word := range strings.Fields(row.Name) {
		require.Equal(t, "alpha", word, "name is cut at a word boundary")
	}
	for _, word := range strings.Fields(row.Summary) {
		require.Equal(t, "alpha", word, "preview is cut at a word boundary")
	}
	require.True(t, utf8.ValidString(row.Name))
	require.True(t, utf8.ValidString(row.Summary))
}

func TestTranscriptPreviewPromotesFirstAssistantProse(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	_, err := h.kernel.AppendTranscript(ctx, h.root, team, raw(userJSON(llm.OriginTyped, "Build the parser")))
	require.NoError(t, err)
	row := teamMetadata(t, h)
	require.Equal(t, "Build the parser", row.Name)
	require.Equal(t, "Build the parser", row.Summary)

	// Thinking and tool calls are not prose.
	_, err = h.kernel.AppendTranscript(ctx, h.root, team, raw(assistantJSON(
		llm.Part{Kind: llm.PartThinking, Text: "consider the grammar"},
		llm.Part{Kind: llm.PartToolCall, ID: "call-1", Name: "read"},
	)))
	require.NoError(t, err)
	require.Equal(t, "Build the parser", teamMetadata(t, h).Summary)

	_, err = h.kernel.AppendTranscript(ctx, h.root, team, raw(assistantJSON(
		llm.Part{Kind: llm.PartText, Text: "Start with the lexer.\nThen parse."},
	)))
	require.NoError(t, err)
	row = teamMetadata(t, h)
	require.Equal(t, "Build the parser", row.Name)
	require.Equal(t, "Start with the lexer. Then parse.", row.Summary)

	// Later replies neither rename the session nor replace the first preview.
	_, err = h.kernel.AppendTranscript(ctx, h.root, team, raw(assistantJSON(llm.Part{Kind: llm.PartText, Text: "A later reply"})))
	require.NoError(t, err)
	row = teamMetadata(t, h)
	require.Equal(t, "Build the parser", row.Name)
	require.Equal(t, "Start with the lexer. Then parse.", row.Summary)
}

func TestTranscriptNeverOverwritesManualMetadata(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	_, err := h.kernel.AppendTranscript(ctx, h.root, team, raw(userJSON(llm.OriginTyped, "Automatic title")))
	require.NoError(t, err)
	require.Equal(t, "Automatic title", teamMetadata(t, h).Name)

	require.NoError(t, h.db.Q().RenameTeam(ctx, storedb.RenameTeamParams{ID: team, Name: "Manual title"}))
	require.NoError(t, h.db.Q().SetTeamSummary(ctx, storedb.SetTeamSummaryParams{ID: team, Summary: "Manual preview"}))
	_, err = h.kernel.AppendTranscript(ctx, h.root, team, raw(
		userJSON(llm.OriginTyped, "A later human message"),
		assistantJSON(llm.Part{Kind: llm.PartText, Text: "A later assistant reply"}),
	))
	require.NoError(t, err)
	row := teamMetadata(t, h)
	require.Equal(t, "Manual title", row.Name)
	require.Equal(t, "Manual preview", row.Summary)
}

func TestTranscriptIgnoresMachineGeneratedUserMessages(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for _, origin := range []llm.Origin{llm.OriginIdentity, llm.OriginTask, llm.OriginNotice, llm.OriginMessage, llm.OriginSystem} {
		_, err := h.kernel.AppendTranscript(ctx, h.root, team, raw(userJSON(origin, "machine text")))
		require.NoError(t, err)
		row := teamMetadata(t, h)
		require.Empty(t, row.Name)
		require.Empty(t, row.Summary)
	}

	_, err := h.kernel.AppendTranscript(ctx, h.root, team, raw(userJSON(llm.OriginTyped, "Real question")))
	require.NoError(t, err)
	row := teamMetadata(t, h)
	require.Equal(t, "Real question", row.Name)
	require.Equal(t, "Real question", row.Summary)

	// Attachments count as human input too.
	h2 := newHarness(t)
	_, err = h2.kernel.AppendTranscript(ctx, h2.root, team, raw(userJSON(llm.OriginUser, "Message with an attachment")))
	require.NoError(t, err)
	row = teamMetadata(t, h2)
	require.Equal(t, "Message with an attachment", row.Name)
}

func TestTranscriptLeavesEmptyConversationUnnamed(t *testing.T) {
	h := newHarness(t)
	row := teamMetadata(t, h)
	require.Empty(t, row.Name)
	require.Empty(t, row.Summary)

	// A user message with no prose does not invent a name.
	_, err := h.kernel.AppendTranscript(context.Background(), h.root, team, raw(userJSON(llm.OriginTyped, "")))
	require.NoError(t, err)
	row = teamMetadata(t, h)
	require.Empty(t, row.Name)
	require.Empty(t, row.Summary)

	_, err = h.kernel.AppendTranscript(context.Background(), h.root, team, raw(userJSON(llm.OriginTyped, "Now with words")))
	require.NoError(t, err)
	row = teamMetadata(t, h)
	require.Equal(t, "Now with words", row.Name)
	require.Equal(t, "Now with words", row.Summary)
}

func TestTranscriptChildSessionDoesNotNameConversation(t *testing.T) {
	h := newHarness(t)
	outside := h.spawn("scout").Caller(t)
	_, err := h.kernel.AppendTranscript(context.Background(), outside, "child-session", raw(
		userJSON(llm.OriginTask, "child task"),
		assistantJSON(llm.Part{Kind: llm.PartText, Text: "child answer"}),
	))
	require.NoError(t, err)
	row := teamMetadata(t, h)
	require.Empty(t, row.Name)
	require.Empty(t, row.Summary)
}

func TestTranscriptConcurrentAppendsNameOnce(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	const writers = 8
	var waiting sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		waiting.Add(1)
		go func() {
			defer waiting.Done()
			_, err := h.kernel.AppendTranscript(ctx, h.root, team, raw(userJSON(llm.OriginTyped, fmt.Sprintf("Question number %d", i))))
			errs <- err
		}()
	}
	waiting.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	row := teamMetadata(t, h)
	require.NotEmpty(t, row.Name)
	require.NotEmpty(t, row.Summary)

	// The first committed append wins; a later one leaves the metadata alone.
	before := row
	_, err := h.kernel.AppendTranscript(ctx, h.root, team, raw(userJSON(llm.OriginTyped, "Last question")))
	require.NoError(t, err)
	row = teamMetadata(t, h)
	require.Equal(t, before.Name, row.Name)
	require.Equal(t, before.Summary, row.Summary)
}

func TestKernelStartBackfillsExistingConversation(t *testing.T) {
	db, dir := openStoreWithConversation(t, "", "", storedMessage{
		role: "user", body: userJSON(llm.OriginTyped, "## Existing opener\nwith more detail"),
	})
	_ = startKernel(t, db, dir)
	row, err := db.Q().GetTeam(context.Background(), team)
	require.NoError(t, err)
	require.Equal(t, "Existing opener", row.Name)
	require.Equal(t, "Existing opener with more detail", row.Summary)
}

func TestKernelStartBackfillKeepsManualMetadata(t *testing.T) {
	db, dir := openStoreWithConversation(t, "Manual title", "Manual preview", storedMessage{
		role: "user", body: userJSON(llm.OriginTyped, "Existing opener"),
	})
	_ = startKernel(t, db, dir)
	row, err := db.Q().GetTeam(context.Background(), team)
	require.NoError(t, err)
	require.Equal(t, "Manual title", row.Name)
	require.Equal(t, "Manual preview", row.Summary)
}

type storedMessage struct {
	role, origin, body string
}

func openStoreWithConversation(t *testing.T, name, summary string, messages ...storedMessage) (*store.Store, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{ID: team, Cwd: dir, Now: 1}); err != nil {
			return err
		}
		if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: "old", TeamID: team, Description: "root", Mode: "root", Status: "idle", Cwd: dir, Now: 1,
		}); err != nil {
			return err
		}
		if name != "" {
			if err := q.RenameTeam(ctx, storedb.RenameTeamParams{ID: team, Name: name}); err != nil {
				return err
			}
		}
		if summary != "" {
			if err := q.SetTeamSummary(ctx, storedb.SetTeamSummaryParams{ID: team, Summary: summary}); err != nil {
				return err
			}
		}
		for i, message := range messages {
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: team, Seq: int64(i + 1), TeamID: team, AgentID: "old",
				Role: message.role, Origin: message.origin, Body: message.body, Now: 1,
			}); err != nil {
				return err
			}
		}
		return nil
	}))
	return db, dir
}

func startKernel(t *testing.T, db *store.Store, dir string) *kernel.Kernel {
	t.Helper()
	k := kernel.New(kernel.Options{
		Team: team, Cwd: dir, Socket: filepath.Join(dir, "k.sock"), Store: db, Layout: paths.Layout{Home: dir},
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return fakes.NewRuntime() },
	})
	require.NoError(t, k.Start(context.Background()))
	t.Cleanup(func() { k.Shutdown(context.Background()) })
	return k
}
