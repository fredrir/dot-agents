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
)

const (
	team     = "team-1"
	settings = `{"concurrency": 4, "maxDepth": 1}`
	waitFor  = 5 * time.Second
	tick     = 10 * time.Millisecond
)

type harness struct {
	t      *testing.T
	dir    string
	db     *store.Store
	fake   *fakeRuntime
	kernel *kernel.Kernel
	root   kernel.Caller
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
	h.fake = newFakeRuntime()
	h.kernel = kernel.New(kernel.Options{
		Team: team, Cwd: h.dir, Socket: filepath.Join(h.dir, "k.sock"), Store: h.db,
		Layout:     paths.Layout{Home: h.dir},
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return h.fake },
	})
	require.NoError(h.t, h.kernel.Start(context.Background()))
	attached, err := h.kernel.Attach(context.Background(), kernel.AttachRequest{
		Cwd: h.dir, Model: "ntnu/model", Thinking: "max",
		Root: &kernel.RootAttach{SettingsJSON: []byte(settings), BridgeEntry: "/bridge/index.ts"},
	})
	require.NoError(h.t, err)
	require.Empty(h.t, attached.Warnings)
	h.root = attached.Caller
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

func (h *harness) spawn(name string) *fakeProcess {
	h.t.Helper()
	result := h.call(h.root, "subagent", map[string]string{"name": name, "description": "do work", "prompt": "Investigate X"})
	require.False(h.t, result.IsError, result.Text)
	require.Equal(h.t, "started subagent "+name, result.Text)
	return h.fake.next(h.t)
}

func (h *harness) inbox(caller kernel.Caller) []kernel.InboxMessage {
	h.t.Helper()
	messages, err := h.kernel.PullInbox(context.Background(), caller)
	require.NoError(h.t, err)
	return messages
}

func (h *harness) eventuallyInbox(caller kernel.Caller, want int) []kernel.InboxMessage {
	h.t.Helper()
	var messages []kernel.InboxMessage
	require.Eventually(h.t, func() bool {
		messages = h.inbox(caller)
		return len(messages) >= want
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
	require.True(t, strings.HasPrefix(process.spec.Prompt, `You are a subagent delegated by agent "lead".`))
	require.Contains(t, process.spec.Prompt, "Investigate X")
	require.Contains(t, process.spec.Prompt, "Your final answer is delivered automatically")
	require.Contains(t, process.spec.Prompt, "remaining levels 0")
	require.Equal(t, "ntnu/model", process.spec.Model)
	require.Equal(t, "max", process.spec.Thinking)
	require.Equal(t, "/bridge/index.ts", process.spec.BridgeEntry)
	require.Equal(t, process.env(kernel.EnvAgent), process.spec.SessionID)
}

func TestSettlementNotifiesParent(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.finish("found it")
	messages := h.eventuallyInbox(h.root, 1)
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
	first.emit(runtime.Event{Kind: runtime.EventSession, SessionFile: "/sessions/scout.jsonl"})
	first.finish("done")
	h.eventuallyInbox(h.root, 1)
	stale := first.caller(t)
	first.exit()
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusStopped }, waitFor, tick)

	result := h.call(h.root, "send_message", map[string]string{"agent": "scout", "message": "one more thing"})
	require.Equal(t, "message delivered to agent scout", result.Text)
	revived := h.fake.next(t)
	require.Equal(t, "/sessions/scout.jsonl", revived.spec.SessionFile)
	require.Empty(t, revived.spec.Prompt)

	fresh := revived.caller(t)
	require.Equal(t, stale.Epoch+1, fresh.Epoch)
	_, err := h.kernel.PullInbox(context.Background(), stale)
	require.Equal(t, domain.CodeStaleLease, domain.CodeOf(err))
	messages := h.inbox(fresh)
	require.Len(t, messages, 1)
	require.Equal(t, []string{"Agent lead sent a message: one more thing"}, messages[0].Parts)
}

func TestDepthLimitRejectsGrandchildren(t *testing.T) {
	h := newHarness(t)
	child := h.spawn("scout").caller(t)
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
	process.finish("result")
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
	first.emit(runtime.Event{Kind: runtime.EventRunStarted})
	require.Eventually(t, func() bool { return h.status("one") == domain.StatusRunning }, waitFor, tick)

	denied := h.call(second.caller(t), "interrupt_agent", map[string]string{"agent": "one"})
	require.True(t, denied.IsError)
	accepted := h.call(h.root, "interrupt_agent", map[string]string{"agent": "one"})
	require.Equal(t, "interrupt requested for agent one", accepted.Text)
	require.True(t, first.wasAborted())
}

func TestListAgentsShowsTree(t *testing.T) {
	h := newHarness(t)
	h.spawn("scout").emit(runtime.Event{Kind: runtime.EventRunStarted})
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	result := h.call(h.root, "list_agents", map[string]any{})
	require.Equal(t, "lead [inactive] — root agent\nscout [running] — do work", result.Text)
}

func TestSecondKernelFencesTheFirst(t *testing.T) {
	h := newHarness(t)
	h.spawn("scout")
	takeover := kernel.New(kernel.Options{
		Team: team, Cwd: h.dir, Socket: filepath.Join(h.dir, "k2.sock"), Store: h.db, Layout: paths.Layout{Home: h.dir},
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return newFakeRuntime() },
	})
	require.NoError(t, takeover.Start(context.Background()))
	t.Cleanup(func() { takeover.Shutdown(context.Background()) })

	_, err := h.kernel.CallTool(context.Background(), kernel.ToolCall{
		Caller: h.root, Name: "send_message", Arguments: []byte(`{"agent":"scout","message":"hi"}`),
	})
	require.Equal(t, domain.CodeFenced, domain.CodeOf(err))
}

func TestResumeRevivesWorkingChildrenWithRestartNotice(t *testing.T) {
	h := newHarness(t)
	process := h.spawn("scout")
	process.emit(
		runtime.Event{Kind: runtime.EventSession, SessionFile: "/sessions/scout.jsonl"},
		runtime.Event{Kind: runtime.EventRunStarted},
	)
	require.Eventually(t, func() bool { return h.status("scout") == domain.StatusRunning }, waitFor, tick)
	h.kernel.Shutdown(context.Background())

	h.boot()
	revived := h.fake.next(t)
	require.Equal(t, "/sessions/scout.jsonl", revived.spec.SessionFile)
	messages := h.inbox(revived.caller(t))
	require.Len(t, messages, 1)
	require.Equal(t, "system", messages[0].Kind)
	require.Equal(t, []string{"Your process was restarted after an interruption. Your previous turn did not finish."}, messages[0].Parts)
}

func TestQueuedChildStartsAfterRestartWithItsTask(t *testing.T) {
	h := newHarness(t)
	h.spawn("scout")
	h.kernel.Shutdown(context.Background())

	h.boot()
	revived := h.fake.next(t)
	require.Contains(t, revived.spec.Prompt, "Investigate X")
}

func TestTaskBoardThroughTools(t *testing.T) {
	h := newHarness(t)
	worker := h.spawn("worker").caller(t)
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
