package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/tools"
)

type fakeApprovals struct {
	mu       sync.Mutex
	requests []agent.ApprovalRequest
	decide   func(agent.ApprovalRequest) (agent.Decision, error)
}

func (f *fakeApprovals) Request(_ context.Context, req agent.ApprovalRequest) (agent.Decision, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	decide := f.decide
	f.mu.Unlock()
	if decide == nil {
		return agent.AllowOnce, nil
	}
	return decide(req)
}

func (f *fakeApprovals) seen() []agent.ApprovalRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agent.ApprovalRequest(nil), f.requests...)
}

type truncateCall struct {
	session  string
	afterSeq int64
}

// truncatingHost is the fake host plus the optional transcript hook.
type truncatingHost struct {
	*host
	mu        sync.Mutex
	truncated []truncateCall
}

func (h *truncatingHost) TruncateTranscript(_ context.Context, session string, afterSeq int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.truncated = append(h.truncated, truncateCall{session: session, afterSeq: afterSeq})
	return nil
}

func (h *truncatingHost) calls() []truncateCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]truncateCall(nil), h.truncated...)
}

type safetyArgs struct {
	dir             string
	root            bool
	mode            agent.Mode
	approvals       agent.Approvals
	approvalTimeout time.Duration
	kernel          []agent.KernelTool
	local           []tools.Tool
	truncate        bool
	steps           []step
}

type safetyRig struct {
	base     *host
	trunc    *truncatingHost
	provider *provider
	events   *recorder
	agent    *agent.Agent
	dir      string
}

func newSafety(t *testing.T, args safetyArgs) *safetyRig {
	t.Helper()
	r := safetyRig{
		base: newHost(), provider: &provider{steps: args.steps}, events: &recorder{}, dir: args.dir,
	}
	var host agent.Host = r.base
	if args.truncate {
		r.trunc = &truncatingHost{host: r.base}
		host = r.trunc
	}
	a, err := agent.New(context.Background(), agent.Options{
		Host: host, Models: catalog{r.provider}, Session: "session", Cwd: args.dir, Root: args.root,
		Attachment: agent.Attachment{Name: "lead", Tools: args.kernel},
		Tools:      append(tools.Core(tools.Workspace{Cwd: args.dir}), args.local...),
		Thinking:   "high", Observer: r.events.observe, Mode: args.mode, Approvals: args.approvals,
		ApprovalTimeout: args.approvalTimeout,
	})
	require.NoError(t, err)
	r.agent = a
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})
	return &r
}

func (r *safetyRig) submit(text string) {
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", text))
}

func (r *safetyRig) settled(t *testing.T, turns int) {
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
		return count >= turns && !r.agent.Status().Running
	}, waitFor, tick)
}

func (r *safetyRig) awaitEvent(t *testing.T, kind agent.EventKind) agent.Event {
	t.Helper()
	var found agent.Event
	require.Eventually(t, func() bool {
		event, ok := r.events.find(kind)
		if ok {
			found = event
		}
		return ok
	}, waitFor, tick)
	return found
}

func writeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

func toolResultMessages(messages []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, len(messages))
	for _, message := range messages {
		if message.Role == llm.RoleTool {
			out = append(out, message)
		}
	}
	return out
}

func TestPlanModeBlocksMutationsDelegationAndKeepsReads(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{}
	subagent := agent.KernelTool{Spec: llm.ToolSpec{Name: protocol.ToolSubagent, Parameters: json.RawMessage(`{}`)}}
	taskUpdate := agent.KernelTool{Spec: llm.ToolSpec{Name: protocol.ToolTaskUpdate, Parameters: json.RawMessage(`{}`)}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModePlan, approvals: approvals,
		kernel: []agent.KernelTool{subagent, taskUpdate},
		steps: []step{
			{calls: []llm.Part{
				call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`),
				call("c2", "bash", `{"command":"echo changed > b.txt"}`),
				call("c3", "read", `{"path":"a.txt"}`),
				call("c4", protocol.ToolSubagent, `{"description":"do work","prompt":"p"}`),
				call("c5", protocol.ToolTaskUpdate, `{"id":"t1","action":"complete"}`),
			}},
			{text: "here is the plan"},
		},
	})
	r.submit("plan this")
	r.settled(t, 1)

	require.Equal(t, "hello\n", readTestFile(t, filepath.Join(dir, "a.txt")))
	_, err := os.Stat(filepath.Join(dir, "b.txt"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.Empty(t, approvals.seen())
	require.Empty(t, r.base.toolCalls())
	_, requested := r.events.find(agent.EventApprovalRequested)
	require.False(t, requested)
	require.Equal(t, agent.ModePlan, r.agent.Status().Mode)

	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 5)
	for i, result := range results {
		require.False(t, result.Parts[0].IsError, "result %d should let the model continue", i)
	}
	require.Contains(t, results[0].Parts[0].Text, "plan mode: no changes were made")
	require.Contains(t, results[0].Parts[0].Text, "edit a.txt")
	require.Contains(t, results[0].Parts[0].Text, "mutating")
	require.NotContains(t, results[0].Parts[0].Text, "arguments:", "plan mode does not repeat the call arguments")
	for _, result := range results {
		require.NotContains(t, result.Parts[0].Text, "arguments:", "only the short plan guidance is repeated")
	}
	require.Contains(t, results[1].Parts[0].Text, "plan mode: no changes were made")
	require.Contains(t, results[2].Parts[0].Text, "hello", "read still runs")
	require.NotContains(t, results[2].Parts[0].Text, "plan mode")
	require.Contains(t, results[3].Parts[0].Text, "plan mode: no changes were made")
	require.Contains(t, results[3].Parts[0].Text, "delegation")
	require.Contains(t, results[4].Parts[0].Text, "plan mode: no changes were made")
	require.Contains(t, results[4].Parts[0].Text, "mutating", "task updates change kernel state")
}

func TestPlanModeBlocksChildMutations(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, mode: agent.ModePlan,
		steps: []step{
			{calls: []llm.Part{
				call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`),
				call("c2", "bash", `{"command":"echo changed > b.txt"}`),
			}},
			{text: "here is the plan"},
		},
	})
	r.submit("plan this")
	r.settled(t, 1)

	require.Equal(t, "hello\n", readTestFile(t, path))
	_, err := os.Stat(filepath.Join(dir, "b.txt"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 2)
	for _, result := range results {
		require.Contains(t, result.Parts[0].Text, "plan mode: no changes were made")
	}
}

func TestAutoModeRunsMutationsWithoutApproval(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeAuto, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "bye\n", readTestFile(t, path))
	require.Empty(t, approvals.seen())
	require.Len(t, r.agent.Checkpoints(), 1)
}

func TestNormalModeAsksBeforeMutatingTool(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "bye\n", readTestFile(t, path))
	requests := approvals.seen()
	require.Len(t, requests, 1)
	request := requests[0]
	require.Equal(t, "c1", request.CallID)
	require.Equal(t, "edit", request.Tool)
	require.Equal(t, "a.txt", request.Label)
	require.Equal(t, agent.ToolClassMutating, request.Class)
	require.Equal(t, agent.ToolClassMutating, request.Risk.Class)
	require.Equal(t, "a.txt", request.Pattern)
	require.True(t, request.Reversible)
	require.NotEmpty(t, request.Reason)
	require.Contains(t, string(request.Arguments), "old_string")
	require.Contains(t, request.Preview, "hello")
	require.Contains(t, request.Preview, "bye")

	requested := r.awaitEvent(t, agent.EventApprovalRequested)
	require.NotNil(t, requested.Approval)
	require.Equal(t, "c1", requested.Approval.CallID)
	resolved := r.awaitEvent(t, agent.EventApprovalResolved)
	require.Equal(t, agent.AllowOnce, resolved.Decision)
	require.False(t, resolved.Cancelled)
	require.Empty(t, r.agent.PendingApprovals())
}

func TestNormalModeDeniesMutation(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.Deny, nil
	}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "not changed"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "hello\n", readTestFile(t, path))
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 1)
	require.Contains(t, results[0].Parts[0].Text, "permission denied")
	require.False(t, results[0].Parts[0].IsError)
	require.Equal(t, "denied", results[0].Parts[0].Summary)
	resolved := r.awaitEvent(t, agent.EventApprovalResolved)
	require.Equal(t, agent.Deny, resolved.Decision)
}

func TestAllowAlwaysCreatesScopedGrant(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.AllowAlways, nil
	}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{
				call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`),
				call("c2", "edit", `{"path":"a.txt","old_string":"bye","new_string":"later"}`),
			}},
			{text: "done"},
		},
	})
	r.submit("change it twice")
	r.settled(t, 1)

	require.Equal(t, "later\n", readTestFile(t, path))
	require.Len(t, approvals.seen(), 1, "allow always covers later calls under the same path grant")
	grants := r.agent.Grants()
	require.Len(t, grants, 1)
	require.Equal(t, "edit", grants[0].Tool)
	require.Equal(t, "a.txt", grants[0].Pattern, "a root file gets an exact path, never a wildcard")
	require.Len(t, r.agent.Checkpoints(), 2)
}

func TestDecideAnswersPendingApproval(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	requested := r.awaitEvent(t, agent.EventApprovalRequested)
	pending := r.agent.PendingApprovals()
	require.Len(t, pending, 1)
	require.Equal(t, "c1", pending[0].CallID)
	require.False(t, r.agent.Resolve("missing", agent.AllowOnce))
	r.agent.Decide(requested.Approval.CallID, agent.AllowOnce)
	r.settled(t, 1)

	require.Equal(t, "bye\n", readTestFile(t, path))
	require.Empty(t, r.agent.PendingApprovals())
}

func TestAbortCancelsPendingApproval(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "unreachable"},
		},
	})
	r.submit("change it")
	r.awaitEvent(t, agent.EventApprovalRequested)
	r.agent.Abort()
	r.settled(t, 1)

	require.Equal(t, "hello\n", readTestFile(t, path))
	require.Empty(t, r.agent.PendingApprovals())
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 1)
	require.Contains(t, results[0].Parts[0].Text, "cancelled")
	require.False(t, results[0].Parts[0].IsError)
	resolved := r.awaitEvent(t, agent.EventApprovalResolved)
	require.Equal(t, agent.Deny, resolved.Decision)
	require.True(t, resolved.Cancelled)
	settled := r.awaitEvent(t, agent.EventSettled)
	require.True(t, settled.Aborted)
}

func TestChildrenDoNotPromptForMutations(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{}
	r := newSafety(t, safetyArgs{
		dir: dir, root: false, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "bye\n", readTestFile(t, path))
	require.Empty(t, approvals.seen())
}

func TestNormalModeAsksBeforeDelegation(t *testing.T) {
	dir := t.TempDir()
	approvals := &fakeApprovals{}
	subagent := agent.KernelTool{Spec: llm.ToolSpec{Name: protocol.ToolSubagent, Parameters: json.RawMessage(`{}`)}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		kernel: []agent.KernelTool{subagent},
		steps: []step{
			{calls: []llm.Part{call("c1", protocol.ToolSubagent, `{"description":"do work","prompt":"p"}`)}},
			{text: "done"},
		},
	})
	r.submit("delegate")
	r.settled(t, 1)

	requests := approvals.seen()
	require.Len(t, requests, 1)
	require.Equal(t, agent.ToolClassDelegation, requests[0].Class)
	require.Equal(t, protocol.ToolSubagent, requests[0].Tool)
	require.Len(t, r.base.toolCalls(), 1, "the allowed kernel call still runs")
}

func TestApprovalHandlerErrorDenies(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.AllowOnce, errors.New("ui gone")
	}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "hello\n", readTestFile(t, path))
	results := toolResultMessages(r.base.transcript("session"))
	require.Contains(t, results[0].Parts[0].Text, "permission denied")
}

func TestModeAccessors(t *testing.T) {
	r := newSafety(t, safetyArgs{dir: t.TempDir(), root: true})
	require.Equal(t, agent.ModeSmart, r.agent.Mode())
	require.Equal(t, agent.ModeSmart, r.agent.Status().Mode)

	r.agent.SetMode(agent.ModePlan)
	require.Equal(t, agent.ModePlan, r.agent.Mode())
	require.Equal(t, agent.ModePlan, r.agent.Status().Mode)

	r.agent.SetMode(agent.ModeAuto)
	require.Equal(t, agent.ModeAuto, r.agent.Mode())

	r.agent.SetMode(agent.ModeNormal)
	require.Equal(t, agent.ModeNormal, r.agent.Mode())

	r.agent.SetMode(agent.Mode("bogus"))
	require.Equal(t, agent.ModeSmart, r.agent.Mode())
}

func TestSetModeSettlesPendingApproval(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.awaitEvent(t, agent.EventApprovalRequested)
	r.agent.SetMode(agent.ModeAuto)
	r.settled(t, 1)

	require.Equal(t, "bye\n", readTestFile(t, path), "auto resolves a waiting request with allow once")
	require.Empty(t, r.agent.PendingApprovals())
}

func TestEditCheckpointRestoresFile(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)
	require.Equal(t, "bye\n", readTestFile(t, path))

	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, 1)
	require.Equal(t, 0, checkpoints[0].Index)
	require.Equal(t, "c1", checkpoints[0].CallID)
	require.Equal(t, "edit", checkpoints[0].Tool)
	require.Equal(t, path, checkpoints[0].Path)
	require.False(t, checkpoints[0].Unreversible)
	require.Equal(t, 1, checkpoints[0].MessageIndex)

	result, err := r.agent.Rewind(-1)
	require.NoError(t, err)
	require.Equal(t, -1, result.Index)
	require.Equal(t, 1, result.Checkpoints)
	require.Equal(t, 1, result.Messages)
	require.Equal(t, []string{path}, result.Restored)
	require.False(t, result.TranscriptTruncated, "the fake host has no truncation hook")
	require.Equal(t, "hello\n", readTestFile(t, path))
	require.Empty(t, r.agent.Checkpoints())
	require.Len(t, r.agent.Messages(), 1)
}

func TestRewindUndoesMultipleCheckpointsInReverseOrder(t *testing.T) {
	dir := t.TempDir()
	a := writeTestFile(t, dir, "a.txt", "hello\n")
	b := filepath.Join(dir, "b.txt")
	r := newSafety(t, safetyArgs{
		dir: dir, steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "one"},
			{calls: []llm.Part{call("c2", "edit", `{"path":"a.txt","old_string":"bye","new_string":"final"}`)}},
			{text: "two"},
			{calls: []llm.Part{call("c3", "write", `{"path":"b.txt","content":"new file\n"}`)}},
			{text: "three"},
		},
	})
	for i, text := range []string{"one", "two", "three"} {
		r.submit(text)
		r.settled(t, i+1)
	}
	require.Len(t, r.agent.Checkpoints(), 3)
	require.Equal(t, "final\n", readTestFile(t, a))
	require.Equal(t, "new file\n", readTestFile(t, b))

	result, err := r.agent.Rewind(0)
	require.NoError(t, err)
	require.Equal(t, 2, result.Checkpoints)
	require.Equal(t, []string{a}, result.Restored)
	require.Equal(t, []string{b}, result.Removed)
	require.Equal(t, "bye\n", readTestFile(t, a), "the later edit was undone first")
	_, err = os.Stat(b)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.Len(t, r.agent.Checkpoints(), 1)

	result, err = r.agent.Rewind(-1)
	require.NoError(t, err)
	require.Equal(t, []string{a}, result.Restored)
	require.Equal(t, "hello\n", readTestFile(t, a))
	require.Empty(t, r.agent.Checkpoints())
}

func TestBashCheckpointIsUnreversible(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, mode: agent.ModeAuto, steps: []step{
			{calls: []llm.Part{call("c1", "bash", `{"command":"printf changed >> a.txt"}`)}},
			{text: "done"},
		},
	})
	r.submit("append")
	r.settled(t, 1)
	require.Equal(t, "hello\nchanged", readTestFile(t, path))

	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, 1)
	require.Equal(t, "bash", checkpoints[0].Tool)
	require.True(t, checkpoints[0].Unreversible)
	require.Contains(t, checkpoints[0].Detail, "printf changed")

	result, err := r.agent.Rewind(-1)
	require.NoError(t, err)
	require.Empty(t, result.Restored)
	require.NotEmpty(t, result.Skipped)
	require.Contains(t, strings.Join(result.Skipped, "\n"), "printf changed")
	require.Equal(t, "hello\nchanged", readTestFile(t, path), "bash effects stay")
}

func TestSnapshotSkipsHugeFiles(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("x", 1<<20+1) + "\nunique\n"
	path := writeTestFile(t, dir, "big.txt", content)
	r := newSafety(t, safetyArgs{
		dir: dir, steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"big.txt","old_string":"unique","new_string":"changed"}`)}},
			{text: "done"},
		},
	})
	r.submit("edit big")
	r.settled(t, 1)

	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, 1)
	require.True(t, checkpoints[0].Unreversible)
	require.Contains(t, checkpoints[0].Detail, "too large")
	result, err := r.agent.Rewind(-1)
	require.NoError(t, err)
	require.NotEmpty(t, result.Skipped)
	require.Contains(t, readTestFile(t, path), "changed")
}

func TestCheckpointMemoryCapMarksLaterChangesUnreversible(t *testing.T) {
	dir := t.TempDir()
	calls := make([]llm.Part, 0, 101)
	for i := range 101 {
		calls = append(calls, call(
			fmt.Sprintf("c%d", i),
			"write",
			fmt.Sprintf(`{"path":"f%d.txt","content":"x"}`, i),
		))
	}
	r := newSafety(t, safetyArgs{
		dir: dir, steps: []step{{calls: calls}, {text: "done"}},
	})
	r.submit("write many")
	r.settled(t, 1)

	checkpoints := r.agent.Checkpoints()
	require.Len(t, checkpoints, 101)
	require.False(t, checkpoints[99].Unreversible)
	require.True(t, checkpoints[100].Unreversible)
	require.Contains(t, checkpoints[100].Detail, "limit")
	result, err := r.agent.Rewind(-1)
	require.NoError(t, err)
	require.NotEmpty(t, result.Skipped)
	_, err = os.Stat(filepath.Join(dir, "f100.txt"))
	require.NoError(t, err, "the change past the cap stays")
	_, err = os.Stat(filepath.Join(dir, "f99.txt"))
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestRewindTruncatesPersistedTranscriptThroughOptionalHost(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, truncate: true, steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)
	require.Equal(t, "bye\n", readTestFile(t, path))

	result, err := r.agent.Rewind(-1)
	require.NoError(t, err)
	require.True(t, result.TranscriptTruncated)
	require.Equal(t, int64(result.Messages), result.TranscriptSeq)
	calls := r.trunc.calls()
	require.Len(t, calls, 1)
	require.Equal(t, "session", calls[0].session)
	require.Equal(t, int64(1), calls[0].afterSeq)
}

func TestRewindRefusesToRunDuringATurn(t *testing.T) {
	block := make(chan struct{})
	r := newSafety(t, safetyArgs{dir: t.TempDir(), steps: []step{{text: "blocked", block: block}}})
	r.submit("wait")
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)
	_, err := r.agent.Rewind(-1)
	require.ErrorContains(t, err, "running")
	close(block)
	r.settled(t, 1)
}
