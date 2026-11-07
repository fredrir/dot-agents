package kernel_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/tests/fakes"
)

func unattachedKernel(t *testing.T) (*kernel.Kernel, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	k := kernel.New(kernel.Options{
		Team: team, Cwd: dir, Socket: filepath.Join(dir, "k.sock"), Store: db,
		Layout:    paths.Layout{Home: dir},
		RootToken: rootToken, SettingsJSON: []byte(settings), BridgeEntry: "/bridge/index.ts",
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return fakes.NewRuntime() },
	})
	require.NoError(t, k.Start(context.Background()))
	t.Cleanup(func() { k.Shutdown(context.Background()) })
	return k, db, dir
}

func TestRootAttachRequiresTokenAndRejectsTakeover(t *testing.T) {
	k, db, dir := unattachedKernel(t)
	ctx := context.Background()

	_, err := k.Attach(ctx, kernel.AttachRequest{Cwd: dir, Root: true})
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "missing token")
	_, err = k.Attach(ctx, kernel.AttachRequest{Cwd: dir, Root: true, RootToken: "wrong"})
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "wrong token")

	first, err := k.Attach(ctx, kernel.AttachRequest{
		Cwd: dir, SessionFile: "legit-session", Model: "m", Root: true, RootToken: rootToken,
	})
	require.NoError(t, err)

	_, err = k.Attach(ctx, kernel.AttachRequest{
		Cwd: dir, SessionFile: "attacker-session", Model: "evil", Root: true, RootToken: rootToken,
	})
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "second root attach")

	root, err := db.Q().GetAgentByPath(ctx, storedb.GetAgentByPathParams{TeamID: team, Path: ""})
	require.NoError(t, err)
	require.Equal(t, "legit-session", root.SessionFile, "the second attach must not replace the first root")
	require.Equal(t, "m", root.Model)

	result, err := k.CallTool(ctx, kernel.ToolCall{Caller: first.Caller, Name: "list_agents", Arguments: []byte(`{}`)})
	require.NoError(t, err)
	require.False(t, result.IsError, result.Text)
}

func TestChildCannotMessageOrInterruptOutsideItsSubtree(t *testing.T) {
	h := newHarness(t)
	one := h.spawn("one")
	two := h.spawn("two")
	oneCaller, twoCaller := one.Caller(t), two.Caller(t)

	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.SendUserMessage(context.Background(), oneCaller, "lead", "forged user message")))
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.SendUserMessage(context.Background(), oneCaller, "two", "sibling")))
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.SendUserMessage(context.Background(), oneCaller, "one", "self")))
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.Interrupt(context.Background(), oneCaller, "two")))
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.Interrupt(context.Background(), oneCaller, "lead")))
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.Interrupt(context.Background(), twoCaller, "one")))

	require.NoError(t, h.kernel.SendUserMessage(context.Background(), h.root, "one", "from the user"))
	messages := h.inbox(oneCaller)
	require.Len(t, messages, 1)
	require.Equal(t, "user", messages[0].Kind)
	require.Equal(t, "lead", messages[0].Sender, "root messages are labelled, never anonymous")
	require.Equal(t, []string{"from the user"}, messages[0].Parts)
	require.NoError(t, h.kernel.Interrupt(context.Background(), h.root, "two"))
}

func TestKernelPlanModeBlocksMutationAndDelegation(t *testing.T) {
	h := newHarness(t)
	caller := h.spawn("scout").Caller(t)
	require.NoError(t, h.kernel.SetMode(kernel.ModePlan))

	blocked := []struct {
		name string
		args string
	}{
		{"subagent", `{"name":"child","description":"d","prompt":"p"}`},
		{"team_task_create", `{"subject":"s","description":"d"}`},
		{"send_message", `{"agent":"lead","message":"hi"}`},
		{"interrupt_agent", `{"agent":"lead"}`},
		{"edit", `{"path":"main.go"}`},
		{"write", `{"path":"main.go","content":"x"}`},
		{"bash", `{"command":"touch pwned"}`},
		{"unknown_tool", `{}`},
	}
	for _, test := range blocked {
		result := h.call(caller, test.name, json.RawMessage(test.args))
		require.False(t, result.IsError, "%s: %s", test.name, result.Text)
		require.Contains(t, result.Text, "plan mode: no changes were made", test.name)
		require.Contains(t, result.Text, "attempted: "+test.name, test.name)
	}

	result := h.call(caller, "list_agents", map[string]any{})
	require.False(t, result.IsError, result.Text)
	require.Contains(t, result.Text, "scout")
	result = h.call(caller, "team_task_list", map[string]any{})
	require.False(t, result.IsError, result.Text)
	// Local read-only tools have no kernel handler, but plan mode must let them
	// through rather than replacing them with a plan block.
	result = h.call(caller, "read", map[string]string{"path": "main.go"})
	require.True(t, result.IsError)
	require.NotContains(t, result.Text, "plan mode")
}

func TestTranscriptSessionsAreBoundToTheirOwner(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	process := h.spawn("scout")
	caller := process.Caller(t)
	process.Emit(runtime.Event{Kind: runtime.EventSession, SessionFile: "/sessions/scout.jsonl"})
	require.Eventually(t, func() bool {
		views, err := h.kernel.Snapshot(ctx)
		require.NoError(t, err)
		for _, view := range views {
			if view.Name == "scout" {
				return view.SessionFile == "/sessions/scout.jsonl"
			}
		}
		return false
	}, waitFor, tick)

	message := raw(`{"role":"user","parts":[{"kind":"text","text":"hello"}]}`)
	_, err := h.kernel.AppendTranscript(ctx, h.root, team, message)
	require.NoError(t, err)
	entries, err := h.kernel.ReadTranscript(ctx, h.root, team, 0)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	_, err = h.kernel.ReadTranscript(ctx, caller, team, 0)
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "child reads root history")
	_, err = h.kernel.AppendTranscript(ctx, caller, team, message)
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "child forges root history")

	_, err = h.kernel.AppendTranscript(ctx, caller, "/sessions/scout.jsonl", message)
	require.NoError(t, err)
	entries, err = h.kernel.ReadTranscript(ctx, caller, "/sessions/scout.jsonl", 0)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	_, err = h.kernel.ReadTranscript(ctx, caller, "/sessions/other.jsonl", 0)
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err))

	// subagent_fork appends its snapshot to a brand-new session before the
	// child row owns it.
	_, err = h.kernel.AppendTranscript(ctx, caller, "fork-session", message)
	require.NoError(t, err)
}

func TestMemberAttachCannotClaimAnotherSession(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	child := h.spawn("one").Caller(t)

	_, err := h.kernel.Attach(ctx, kernel.AttachRequest{Caller: child, SessionFile: team})
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "members must not claim the team session")

	_, err = h.kernel.Attach(ctx, kernel.AttachRequest{Caller: child, SessionFile: "/sessions/one.jsonl"})
	require.NoError(t, err)
	_, err = h.kernel.Attach(ctx, kernel.AttachRequest{Caller: child, SessionFile: "/sessions/other.jsonl"})
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "a member cannot swap its recorded session")
}
