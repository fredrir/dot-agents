package kernel_test

import (
	"context"
	"encoding/json"
	"os"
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

// TestMemberAttachCannotClaimRoot covers the confirmed escalation: a child that
// learns the root id and epoch from Snapshot/attach plus a guessed small epoch
// must not attach as the root.
func TestMemberAttachCannotClaimRoot(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	child := h.spawn("one").Caller(t)
	rootID := h.root.AgentID
	require.NotEmpty(t, rootID)

	for _, epoch := range []int64{1, h.root.Epoch, h.root.Epoch + 1} {
		_, err := h.kernel.Attach(ctx, kernel.AttachRequest{
			Caller: kernel.Caller{AgentID: rootID, Epoch: epoch},
		})
		require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "epoch %d", epoch)
	}
	_, err := h.kernel.Attach(ctx, kernel.AttachRequest{})
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "an empty caller is not a member")

	// Only the token-authenticated root path may authorize root actions.
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.AuthorizeRoot(ctx, kernel.Caller{AgentID: rootID, Epoch: h.root.Epoch}, "")))
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(
		h.kernel.AuthorizeRoot(ctx, h.root, "wrong")))
	require.NoError(t, h.kernel.AuthorizeRoot(ctx, h.root, rootToken), "the real root still shuts down")

	// The child's own attach still works.
	attached, err := h.kernel.Attach(ctx, kernel.AttachRequest{Caller: child})
	require.NoError(t, err)
	require.Equal(t, child, attached.Caller)
}

// TestStoppedAgentCannotAttach keeps a process from a stopped agent (including
// one that survived a kernel restart) from reclaiming its lease.
func TestStoppedAgentCannotAttach(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	process := h.spawn("scout")
	caller := process.Caller(t)
	process.Exit()
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusStopped }, waitFor, tick)

	_, err := h.kernel.Attach(ctx, kernel.AttachRequest{Caller: caller})
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(err), "the epoch is unchanged, but the process is gone")
}

// TestKernelRestartInvalidatesChildLeases checks that Start bumps child epochs,
// so a child process that outlives its kernel cannot attach or act.
func TestKernelRestartInvalidatesChildLeases(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	process := h.spawn("scout")
	process.Emit(runtime.Event{Kind: runtime.EventSession, SessionFile: "/sessions/scout.jsonl"})
	process.Finish("done")
	h.eventuallyInbox(h.root)
	stale := process.Caller(t)
	h.kernel.Shutdown(ctx)

	h.boot()
	_, err := h.kernel.Attach(ctx, kernel.AttachRequest{Caller: stale})
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(err))
	_, err = h.kernel.PullInbox(ctx, stale)
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(err))
	_, err = h.kernel.CallTool(ctx, kernel.ToolCall{
		Caller: stale, Name: "list_agents", Arguments: []byte(`{}`),
	})
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(err))
}

// TestSiblingCannotHijackDialogResponder binds a responder attach and its tool
// calls to the agent that raised the dialog, not just to a dialog id and epoch.
func TestSiblingCannotHijackDialogResponder(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	child := h.spawn("scout")
	sibling := h.spawn("other").Caller(t)
	dialog := runtime.Dialog{RequestID: "ui-1", Method: "confirm", Title: "Run?"}
	child.Emit(
		runtime.Event{Kind: runtime.EventSession, SessionFile: "/sessions/scout.jsonl"},
		runtime.Event{Kind: runtime.EventRunStarted},
		runtime.Event{Kind: runtime.EventDialog, Dialog: &dialog},
	)
	responder := h.fake.Next(t).Responder(t)
	require.Equal(t, child.Caller(t).AgentID, responder.AgentID, "the responder is a fork of the child")

	forged := kernel.Caller{AgentID: sibling.AgentID, Epoch: responder.Epoch, DialogID: responder.DialogID}
	_, err := h.kernel.Attach(ctx, kernel.AttachRequest{Caller: forged})
	require.Equal(t, domain.CodeUnauthorized, domain.CodeOf(err), "a sibling cannot attach as the responder")
	denied, err := h.kernel.CallTool(ctx, kernel.ToolCall{
		Caller: forged, Name: "answer_dialog",
		Arguments: []byte(`{"dialog_id":1,"confirmed":true}`),
	})
	require.NoError(t, err)
	require.True(t, denied.IsError, denied.Text)
	require.Contains(t, denied.Text, "not your dialog")

	answer, err := h.kernel.CallTool(ctx, kernel.ToolCall{
		Caller: responder, Name: "answer_dialog",
		Arguments: []byte(`{"dialog_id":1,"confirmed":true}`),
	})
	require.NoError(t, err)
	require.False(t, answer.IsError, answer.Text)
	require.Equal(t, "answered dialog 1", answer.Text)
	require.True(t, *child.Answer(t).Answer.Confirmed)
}

// TestDelegatedCwdStaysInsideWorkspace stops a child from moving its own
// workspace boundary to /, ~ or any absolute directory it names.
func TestDelegatedCwdStaysInsideWorkspace(t *testing.T) {
	h := newHarness(t)
	outside := t.TempDir()
	for _, cwd := range []string{"/", "~", outside} {
		result := h.call(h.root, "subagent", map[string]string{
			"name": "escape", "description": "d", "prompt": "p", "cwd": cwd,
		})
		require.True(t, result.IsError, "cwd %s: %s", cwd, result.Text)
		require.Contains(t, result.Text, "workspace", cwd)
	}

	// A symlink inside the workspace that points outside is not a workspace.
	require.NoError(t, os.Symlink(outside, filepath.Join(h.dir, "link")))
	result := h.call(h.root, "subagent", map[string]string{
		"name": "linked", "description": "d", "prompt": "p", "cwd": "link",
	})
	require.True(t, result.IsError, result.Text)

	sub := filepath.Join(h.dir, "pkg")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	result = h.call(h.root, "subagent", map[string]string{
		"name": "inside", "description": "d", "prompt": "p", "cwd": "pkg",
	})
	require.False(t, result.IsError, result.Text)
	require.Equal(t, sub, h.fake.Next(t).Spec.Cwd)
}
