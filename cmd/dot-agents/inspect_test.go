package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/receipt"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

func TestDecodeReceiptDecodesEveryColumn(t *testing.T) {
	row := storedb.Receipt{
		Breakdown:    `{"system":"prompt","toolNames":["read"],"messages":2,"totalChars":10}`,
		ContextFiles: `[{"path":"README.md","chars":7}]`,
		Skills:       `["review"]`,
	}

	breakdown, files, skills, err := decodeReceipt(row)
	require.NoError(t, err)
	require.Equal(t, "prompt", breakdown.System)
	require.Equal(t, []string{"read"}, breakdown.ToolNames)
	require.Len(t, files, 1)
	require.Equal(t, "README.md", files[0].Path)
	require.Equal(t, int64(7), files[0].Chars)
	require.Equal(t, []string{"review"}, skills)
}

// TestDecodeReceiptKeepsEqualEmptyColumns covers the old map keyed by payload:
// identical columns collapsed into one entry, so one field was never decoded
// and serialized as null instead of [].
func TestDecodeReceiptKeepsEqualEmptyColumns(t *testing.T) {
	row := storedb.Receipt{Breakdown: `{}`, ContextFiles: `[]`, Skills: `[]`}

	_, files, skills, err := decodeReceipt(row)
	require.NoError(t, err)
	require.NotNil(t, files, "context files must not be dropped when payloads collide")
	require.NotNil(t, skills, "skills must not be dropped when payloads collide")
	require.Empty(t, files)
	require.Empty(t, skills)
}

func TestDecodeReceiptNamesTheFailingColumn(t *testing.T) {
	row := storedb.Receipt{Breakdown: `{}`, ContextFiles: `nope`, Skills: `[]`}

	_, _, _, err := decodeReceipt(row)
	require.ErrorContains(t, err, "context files")
}

// captureStdout runs fn with os.Stdout redirected and returns what it printed.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	defer func() { _ = r.Close() }()

	fn()
	require.NoError(t, w.Close())
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(data)
}

func seedUnsafeState(t *testing.T) (env, paths.Layout) {
	t.Helper()
	ctx := context.Background()
	layout := paths.Layout{Home: t.TempDir()}
	require.NoError(t, paths.Ensure(layout.Home, layout.Logs()))
	db, err := store.Open(ctx, layout.Database())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	payload, err := json.Marshal(map[string]any{
		"instructions": "system prompt",
		"tools": []any{map[string]any{
			"name":        "read",
			"description": "read \x1b]52;c;SGVsbG8=\x07 \x1bPq#0;2;0;0;0#0~~@@\x1b\\ files",
		}},
	})
	require.NoError(t, err)
	payloadPath := filepath.Join(layout.Home, "payload.json")
	require.NoError(t, os.WriteFile(payloadPath, payload, 0o600))

	breakdown, err := json.Marshal(receipt.Breakdown{
		Categories: []receipt.Category{{Name: "system\x1b]0;owned\x07", Chars: 10}},
		System:     "system \x1b]0;owned\x07 prompt \u202e hidden",
		ToolNames:  []string{"read\x1b[31m", "bash\x1bPq#0;2;0;0;0#0~~@@\x1b\\"},
		Messages:   1,
		TotalChars: 10,
	})
	require.NoError(t, err)
	files, err := json.Marshal([]receipt.ContextFile{{
		Path:  "/tmp/\x1b]8;;https://evil\x1b\\AGENTS.md\x1b]8;;\x1b\\",
		Chars: 3,
	}})
	require.NoError(t, err)
	skills, err := json.Marshal([]string{"review\x1b]52;c;SGVsbG8=\x07", "test\u009b31m"})
	require.NoError(t, err)

	require.NoError(t, db.Tx(ctx, func(q *storedb.Queries) error {
		if err := q.UpsertTeam(ctx, storedb.UpsertTeamParams{
			ID: "team", Cwd: "/work/\x1b]0;title\x07repo", Now: 1,
		}); err != nil {
			return err
		}
		if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
			ID: "a1", TeamID: "team", Name: "lead", Path: "", Description: "lead\x1b]52;c;x\x07 description",
			Mode: "root", Status: "idle", Cwd: "/work/repo", Now: 1,
		}); err != nil {
			return err
		}
		if err := q.UpsertReceipt(ctx, storedb.UpsertReceiptParams{
			AgentID: "a1", Now: 2, PayloadPath: payloadPath, PayloadBytes: int64(len(payload)),
			Breakdown: string(breakdown), ContextFiles: string(files), Skills: string(skills),
		}); err != nil {
			return err
		}
		_, err := q.InsertPin(ctx, storedb.InsertPinParams{
			AgentID: "a1", Author: "user\x1b]0;author\x07", Now: 3,
			Body: "pinned \x1bPq#0;2;0;0;0#0~~@@\x1b\\ and \x1b]52;c;SGVsbG8=\x07text",
		})
		return err
	}))
	return env{ctx: ctx, layout: layout}, layout
}

func TestContextHumanOutputStripsControlSequences(t *testing.T) {
	e, _ := seedUnsafeState(t)
	out := captureStdout(t, func() {
		require.NoError(t, (&contextCmd{
			teamFlag: teamFlag{Team: "team"}, Agent: "lead", Full: true,
		}).Run(e))
	})

	for _, control := range []string{"\x1b", "\x07", "\u009b", "\u202e"} {
		require.NotContains(t, out, control, "human output must not contain %q", control)
	}
	require.Contains(t, out, "system")
	require.Contains(t, out, "hidden")
	require.Contains(t, out, "read")
	require.Contains(t, out, "review")
}

func TestContextJSONOutputStaysValid(t *testing.T) {
	e, _ := seedUnsafeState(t)
	out := captureStdout(t, func() {
		require.NoError(t, (&contextCmd{teamFlag: teamFlag{Team: "team"}, Agent: "lead", JSON: true}).Run(e))
	})
	require.NotContains(t, out, "\x1b", "JSON escapes controls instead of emitting them")
	var report receiptReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Equal(t, "lead", report.Agent)
	require.Equal(t, "team", report.Team)
	// JSON represents the ESC as the two characters \u001b; decoding restores
	// the stored data unchanged, which is the contract of machine output.
	require.Contains(t, report.System, "\x1b")
}

func TestListHumanOutputStripsControlSequences(t *testing.T) {
	e, _ := seedUnsafeState(t)
	out := captureStdout(t, func() {
		require.NoError(t, (&lsCmd{teamFlag: teamFlag{Team: "team"}}).Run(e))
	})
	require.NotContains(t, out, "\x1b")
	require.NotContains(t, out, "\x07")
	require.Contains(t, out, "repo")
	require.Contains(t, out, "description")
}

func TestPinsHumanOutputStripsControlSequences(t *testing.T) {
	e, _ := seedUnsafeState(t)
	out := captureStdout(t, func() {
		require.NoError(t, (&pinsCmd{teamFlag: teamFlag{Team: "team"}, Agent: "lead"}).Run(e))
	})
	require.NotContains(t, out, "\x1b")
	require.NotContains(t, out, "\x07")
	require.Contains(t, out, "pinned")
	require.Contains(t, out, "text")
}
