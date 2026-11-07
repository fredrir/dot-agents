package kernel_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/tests/fakes"
)

const (
	team      = "team-1"
	settings  = `{"concurrency": 4, "maxDepth": 1}`
	rootToken = "test-root-token"
	waitFor   = 5 * time.Second
	tick      = 10 * time.Millisecond
)

type harness struct {
	t          *testing.T
	dir        string
	db         *store.Store
	fake       *fakes.Runtime
	kernel     *kernel.Kernel
	root       kernel.Caller
	rootAttach kernel.AttachResult
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	h := &harness{t: t, dir: dir, db: db}
	h.boot()
	return h
}

func (h *harness) boot() {
	h.t.Helper()
	h.fake = fakes.NewRuntime()
	h.kernel = kernel.New(kernel.Options{
		Team: team, Cwd: h.dir, Socket: filepath.Join(h.dir, "k.sock"), Store: h.db,
		Layout:    paths.Layout{Home: h.dir},
		RootToken: rootToken, SettingsJSON: []byte(settings), BridgeEntry: "/bridge/index.ts",
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return h.fake },
	})
	require.NoError(h.t, h.kernel.Start(context.Background()))
	attached, err := h.kernel.Attach(context.Background(), kernel.AttachRequest{
		Cwd: h.dir, Model: "ntnu/model", Thinking: "max",
		Root: true, RootToken: rootToken,
	})
	require.NoError(h.t, err)
	require.Empty(h.t, attached.Warnings)
	h.root = attached.Caller
	h.rootAttach = attached
	h.t.Cleanup(func() { h.kernel.Shutdown(context.Background()) })
}

func (h *harness) call(caller kernel.Caller, tool string, args any) kernel.ToolResult {
	h.t.Helper()
	encoded, err := json.Marshal(args)
	require.NoError(h.t, err)
	result, err := h.kernel.CallTool(context.Background(), kernel.ToolCall{
		Caller: caller, CallID: "call", Name: tool, Arguments: encoded,
	})
	require.NoError(h.t, err)
	return result
}

func (h *harness) spawn(name string) *fakes.Process {
	h.t.Helper()
	result := h.call(h.root, "subagent", map[string]string{"name": name, "description": "do work", "prompt": "Investigate X"})
	require.False(h.t, result.IsError, result.Text)
	require.Equal(h.t, "started subagent "+name, result.Text)
	return h.fake.Next(h.t)
}

func (h *harness) inbox(caller kernel.Caller) []kernel.InboxMessage {
	h.t.Helper()
	messages, err := h.kernel.PullInbox(context.Background(), caller)
	require.NoError(h.t, err)
	return messages
}

func (h *harness) eventuallyInbox(caller kernel.Caller) []kernel.InboxMessage {
	h.t.Helper()
	var messages []kernel.InboxMessage
	require.Eventually(h.t, func() bool {
		messages = h.inbox(caller)
		return len(messages) > 0
	}, waitFor, tick)
	return messages
}

func (h *harness) status(name string) domain.Status {
	h.t.Helper()
	views, err := h.kernel.Snapshot(context.Background())
	require.NoError(h.t, err)
	for _, view := range views {
		if view.Name == name {
			return view.Status
		}
	}
	h.t.Fatalf("agent %s not found", name)
	return ""
}

func TestSpawnSendsIdentityPromptAndInheritsRoute(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	require.True(t, strings.HasPrefix(process.Spec.Prompt, `You are a subagent delegated by agent "lead".`))
	require.Contains(t, process.Spec.Prompt, "Investigate X")
	require.Contains(t, process.Spec.Prompt, "Your final answer is delivered automatically")
	require.NotContains(t, process.Spec.Prompt, "remaining levels 0")
	require.Equal(t, "ntnu/model", process.Spec.Model)
	require.Equal(t, "max", process.Spec.Thinking)
	require.Equal(t, "/bridge/index.ts", process.Spec.BridgeEntry)
	require.True(t, process.Spec.ForwardDialogs)
	require.Equal(t, kernel.ModeSmart, process.Spec.Mode, "smart is the team and child default")
	require.Equal(t, process.Env(kernel.EnvAgent), process.Spec.SessionID)
}

func TestSpawnInheritsTeamMode(t *testing.T) {
	h := newHarness(t)
	require.Equal(t, kernel.ModeSmart, h.kernel.Mode(), "the kernel defaults to smart")
	require.NoError(t, h.kernel.SetMode(kernel.ModeAuto))
	process := h.spawn("scout")
	require.Equal(t, kernel.ModeAuto, process.Spec.Mode, "a child starts in the team's current mode")

	require.NoError(t, h.kernel.SetMode(kernel.ModeSmart))
	require.Equal(t, kernel.ModeSmart, h.kernel.Mode())
	require.Eventually(t, func() bool {
		return len(process.Modes()) == 1 && process.Modes()[0] == kernel.ModeSmart
	}, waitFor, tick)
	require.Equal(t, kernel.ModeSmart, process.Mode())
}

func TestModeChangeReachesLiveChildren(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	require.Equal(t, kernel.ModeSmart, process.Spec.Mode)

	require.NoError(t, h.kernel.SetMode(kernel.ModePlan))
	require.Eventually(t, func() bool {
		return len(process.Modes()) == 1 && process.Modes()[0] == kernel.ModePlan
	}, waitFor, tick)
	require.Equal(t, kernel.ModePlan, process.Mode())
	require.Equal(t, kernel.ModePlan, h.kernel.Mode())
	require.False(t, process.WasAborted(), "changing mode must not interrupt the child")
}

func TestInvalidModeIsRejectedWithoutChangingTeam(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")

	require.Error(t, h.kernel.SetMode("bogus"))
	require.Equal(t, kernel.ModeSmart, h.kernel.Mode())
	require.Empty(t, process.Modes())
}

func TestSettlementNotifiesParent(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.Finish("found it")
	messages := h.eventuallyInbox(h.root)
	require.Equal(t, "notice", messages[0].Kind)
	require.Equal(t, "scout", messages[0].Sender)
	require.Equal(t, []string{
		"Background subagent scout finished and will do no further work unless you send it more.",
		"Its closing message:", "found it",
	}, messages[0].Parts)
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusIdle }, waitFor, tick)

	require.NoError(t, h.kernel.AckInbox(context.Background(), h.root, []int64{messages[0].Seq}))
	require.Empty(t, h.inbox(h.root))
}

func TestMessageToStoppedChildRevivesItWithNewLease(t *testing.T) {
	h := newHarness(t)
	first := h.spawn("scout")
	first.Emit(runtime.Event{Kind: runtime.EventSession, SessionFile: "/sessions/scout.jsonl"})
	first.Finish("done")
	h.eventuallyInbox(h.root)
	stale := first.Caller(t)
	first.Exit()
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusStopped }, waitFor, tick)

	result := h.call(h.root, "send_message", map[string]string{"agent": "scout", "message": "one more thing"})
	require.Equal(t, "message delivered to agent scout", result.Text)
	revived := h.fake.Next(t)
	require.Equal(t, "/sessions/scout.jsonl", revived.Spec.SessionFile)
	require.Empty(t, revived.Spec.Prompt)

	fresh := revived.Caller(t)
	require.Equal(t, stale.Epoch+1, fresh.Epoch)
	_, err := h.kernel.PullInbox(context.Background(), stale)
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(err))
	messages := h.inbox(fresh)
	require.Len(t, messages, 1)
	require.Equal(t, []string{"Agent lead sent a message: one more thing"}, messages[0].Parts)
}

func TestDepthLimitRejectsGrandchildren(t *testing.T) {
	h := newHarness(t)
	child := h.spawn("scout").Caller(t)
	result := h.call(child, "subagent", map[string]string{"description": "x", "prompt": "y"})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "delegation depth limit reached")
}

func TestInvalidNamesAreModelFacingErrors(t *testing.T) {
	h := newHarness(t)
	result := h.call(h.root, "subagent", map[string]string{"name": "Bad Name", "description": "x", "prompt": "y"})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "is invalid")
}

func TestWaitAgentReturnsWhenInputArrives(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	done := make(chan kernel.ToolResult, 1)
	go func() {
		done <- h.call(h.root, "wait_agent", map[string]int{"timeout_ms": 60_000})
	}()
	time.Sleep(50 * time.Millisecond)
	process.Finish("result")
	select {
	case result := <-done:
		require.JSONEq(t, `{"timedOut":false}`, result.Text)
	case <-time.After(waitFor):
		t.Fatal("wait_agent did not return on new input")
	}
}

func TestWaitAgentValidatesTimeout(t *testing.T) {
	h := newHarness(t)
	result := h.call(h.root, "wait_agent", map[string]int{"timeout_ms": 5})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "timeout_ms must be an integer from 10000 through 3600000")
}

func TestInterruptRequiresAncestry(t *testing.T) {
	h := newHarness(t)
	first := h.spawn("one")
	second := h.spawn("two")
	first.Emit(runtime.Event{Kind: runtime.EventRunStarted})
	require.Eventually(t, func() bool { return h.status("one") == domain.StatusRunning }, waitFor, tick)

	denied := h.call(second.Caller(t), "interrupt_agent", map[string]string{"agent": "one"})
	require.True(t, denied.IsError)
	accepted := h.call(h.root, "interrupt_agent", map[string]string{"agent": "one"})
	require.Equal(t, "interrupt requested for agent one", accepted.Text)
	require.True(t, first.WasAborted())
}

func TestListAgentsShowsTree(t *testing.T) {
	h := newHarness(t)
	h.spawn("scout").Emit(runtime.Event{Kind: runtime.EventRunStarted})
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	result := h.call(h.root, "list_agents", map[string]any{})
	require.Equal(t, "lead [inactive] — root agent\nscout [running] — do work", result.Text)
}

func TestSecondKernelFencesTheFirst(t *testing.T) {
	h := newHarness(t)
	h.spawn("scout")
	takeover := kernel.New(kernel.Options{
		Team: team, Cwd: h.dir, Socket: filepath.Join(h.dir, "k2.sock"), Store: h.db, Layout: paths.Layout{Home: h.dir},
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return fakes.NewRuntime() },
	})
	require.NoError(t, takeover.Start(context.Background()))
	t.Cleanup(func() { takeover.Shutdown(context.Background()) })

	_, err := h.kernel.CallTool(context.Background(), kernel.ToolCall{
		Caller: h.root, Name: "send_message", Arguments: []byte(`{"agent":"scout","message":"hi"}`),
	})
	require.Equal(t, domain.CodeFenced, domain.CodeOf(err))
}

func TestNewTeamUsesLaunchCwd(t *testing.T) {
	h := newHarness(t)
	teamRow, err := h.db.Q().GetTeam(context.Background(), team)
	require.NoError(t, err)
	require.Equal(t, h.dir, teamRow.Cwd)
	root, err := h.db.Q().GetAgentByPath(context.Background(), storedb.GetAgentByPathParams{TeamID: team, Path: ""})
	require.NoError(t, err)
	require.Equal(t, h.dir, root.Cwd)
}

func TestResumeUsesStoredTeamCwd(t *testing.T) {
	h := newHarness(t)
	original := h.dir
	h.kernel.Shutdown(context.Background())

	launch := t.TempDir()
	fake := fakes.NewRuntime()
	resumed := kernel.New(kernel.Options{
		Team: team, Cwd: launch, Socket: filepath.Join(launch, "k2.sock"), Store: h.db,
		Layout:    paths.Layout{Home: original},
		RootToken: rootToken, SettingsJSON: []byte(settings), BridgeEntry: "/bridge/index.ts",
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return fake },
	})
	require.NoError(t, resumed.Start(context.Background()))
	t.Cleanup(func() { resumed.Shutdown(context.Background()) })

	attached, err := resumed.Attach(context.Background(), kernel.AttachRequest{
		Cwd: launch, Model: "ntnu/model", Thinking: "max",
		Root: true, RootToken: rootToken,
	})
	require.NoError(t, err)

	teamRow, err := h.db.Q().GetTeam(context.Background(), team)
	require.NoError(t, err)
	require.Equal(t, original, teamRow.Cwd, "resume must not move the conversation")
	root, err := h.db.Q().GetAgentByPath(context.Background(), storedb.GetAgentByPathParams{TeamID: team, Path: ""})
	require.NoError(t, err)
	require.Equal(t, original, root.Cwd, "the root route runs in the stored project")

	result, err := resumed.CallTool(context.Background(), kernel.ToolCall{
		Caller: attached.Caller, CallID: "call", Name: "subagent",
		Arguments: []byte(`{"name":"scout","description":"do work","prompt":"Investigate X"}`),
	})
	require.NoError(t, err)
	require.False(t, result.IsError, result.Text)
	process := fake.Next(t)
	require.Equal(t, original, process.Spec.Cwd, "new children inherit the stored project")
}

func TestResumeRevivesWorkingChildrenWithRestartNotice(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.Emit(
		runtime.Event{Kind: runtime.EventSession, SessionFile: "/sessions/scout.jsonl"},
		runtime.Event{Kind: runtime.EventRunStarted},
	)
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	h.kernel.Shutdown(context.Background())

	h.boot()
	revived := h.fake.Next(t)
	require.Equal(t, "/sessions/scout.jsonl", revived.Spec.SessionFile)
	messages := h.inbox(revived.Caller(t))
	require.Len(t, messages, 1)
	require.Equal(t, "system", messages[0].Kind)
	require.Equal(t, []string{"Your process was restarted after an interruption. Your previous turn did not finish."}, messages[0].Parts)
}

func TestQueuedChildStartsAfterRestartWithItsTask(t *testing.T) {
	h := newHarness(t)
	h.spawn("scout")
	h.kernel.Shutdown(context.Background())

	h.boot()
	revived := h.fake.Next(t)
	require.Contains(t, revived.Spec.Prompt, "Investigate X")
}

func TestConsumedTaskIsNotReplayedAfterRestart(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.Emit(runtime.Event{Kind: runtime.EventRunStarted})
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	h.kernel.Shutdown(context.Background())

	h.boot()
	revived := h.fake.Next(t)
	require.Empty(t, revived.Spec.Prompt)
}

func TestTaskBoardThroughTools(t *testing.T) {
	h := newHarness(t)
	worker := h.spawn("worker").Caller(t)
	created := h.call(h.root, "team_task_create", map[string]any{
		"subject": "Parse config", "description": "Add parser", "write_scopes": []string{"./internal/config/"},
	})
	require.False(t, created.IsError, created.Text)
	var task domain.TaskView
	require.NoError(t, json.Unmarshal([]byte(created.Text), &task))
	require.Equal(t, "task-1", task.ID)
	require.Equal(t, []string{"internal/config"}, task.WriteScopes)

	claimed := h.call(worker, "team_task_update", map[string]any{"task_id": "task-1", "expected_revision": 1, "action": "claim"})
	require.False(t, claimed.IsError, claimed.Text)
	require.Contains(t, claimed.Text, `"owner":"worker"`)

	stale := h.call(worker, "team_task_update", map[string]any{"task_id": "task-1", "expected_revision": 1, "action": "complete"})
	require.True(t, stale.IsError)
	require.Contains(t, stale.Text, "stale team task")

	listed := h.call(h.root, "team_task_list", map[string]any{"owner": "worker"})
	require.Contains(t, listed.Text, `"id":"task-1"`)
}

func TestPinsAppearInCompactionMarker(t *testing.T) {
	h := newHarness(t)
	pinned := h.call(h.root, "pin", map[string]string{"text": "never touch prod"})
	require.JSONEq(t, `{"id":1}`, pinned.Text)
	marker, err := h.kernel.RecordCompaction(context.Background(), kernel.CompactionRecord{Caller: h.root, TokensBefore: 5000})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(marker, `You are the root agent. Your name is "lead".`))
	require.Contains(t, marker, "[pin 1] never touch prod")

	unpinned := h.call(h.root, "unpin", map[string]int{"id": 1})
	require.JSONEq(t, `{"removed":true}`, unpinned.Text)
}

func TestRecordRequestStoresReceipt(t *testing.T) {
	h := newHarness(t)
	payload := []byte(`{"instructions":"sys","tools":[{"name":"subagent"}],"input":[{"role":"user","content":"hi"}]}`)
	require.NoError(t, h.kernel.RecordRequest(context.Background(), kernel.RequestRecord{Caller: h.root, Payload: payload}))
	row, err := h.db.Q().GetReceipt(context.Background(), h.root.AgentID)
	require.NoError(t, err)
	require.Equal(t, int64(len(payload)), row.PayloadBytes)
	require.FileExists(t, row.PayloadPath)
}

func toolCall(caller kernel.Caller, name, args string) kernel.ToolCall {
	return kernel.ToolCall{Caller: caller, CallID: "call", Name: name, Arguments: []byte(args)}
}
