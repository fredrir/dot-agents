package agent_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
)

func call(id, name, args string) llm.Part {
	return llm.Part{Kind: llm.PartToolCall, ID: id, Name: name, Arguments: args}
}

func TestToolTurnRunsLocalToolAndPersistsEverything(t *testing.T) {
	r := start(t, false, nil, step{thinking: "plan", calls: []llm.Part{call("c1", "echo", `{"x":1}`)}}, step{text: "all done"})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "go"))
	r.settled(t, 1)

	saved := r.host.transcript("session")
	require.Equal(t, []llm.Role{llm.RoleUser, llm.RoleAssistant, llm.RoleTool, llm.RoleAssistant}, roles(saved))
	reply := saved[1]
	require.Equal(t, llm.StopToolUse, reply.StopReason)
	require.Equal(t, ref, reply.Model)
	require.Equal(t, `label:{"x":1}`, reply.ToolCalls()[0].Label)
	require.Equal(t, `echoed {"x":1}`, saved[2].Parts[0].Text)
	require.Equal(t, "1 line", saved[2].Parts[0].Summary)
	require.Equal(t, "all done", saved[3].Text())
	require.Equal(t, "high", r.provider.request(0).Effort)
	require.Equal(t, []bool{true, false}, r.host.activity)
}

func TestTypedInputDuringATurnSteersTheNextRequest(t *testing.T) {
	block := make(chan struct{})
	r := start(t, false, nil, step{calls: []llm.Part{call("c1", "echo", `{}`)}, block: block}, step{text: "steered"})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "first"))
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "also this"))
	close(block)
	r.settled(t, 1)

	second := r.provider.request(1).Messages
	require.Equal(t, "also this", second[len(second)-1].Text())
	require.Equal(t, 2, r.provider.count(), "steering joins the running turn instead of starting another")
}

func TestAbortStopsTheTurnAndReturnsQueuedTypedInput(t *testing.T) {
	r := start(t, false, nil, step{text: "partial", block: make(chan struct{})})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "first"))
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "never sent"))
	r.agent.Abort()
	r.settled(t, 1)

	restored, ok := r.events.find(agent.EventRestored)
	require.True(t, ok)
	require.Equal(t, []string{"never sent"}, restored.Texts)
	settled, _ := r.events.find(agent.EventSettled)
	require.True(t, settled.Aborted)
	saved := r.host.transcript("session")
	require.Equal(t, llm.StopAborted, saved[len(saved)-1].StopReason)
	require.Equal(t, "partial", saved[len(saved)-1].Text())
}

func TestAbortedRepliesReplayOnlyTheirText(t *testing.T) {
	r := start(t, false, nil, step{text: "partial", block: make(chan struct{})}, step{text: "fresh"})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "first"))
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)
	r.agent.Abort()
	r.settled(t, 1)
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "again"))
	r.settled(t, 2)

	messages := r.provider.request(1).Messages
	aborted := messages[1]
	require.Equal(t, llm.RoleAssistant, aborted.Role)
	for _, part := range aborted.Parts {
		require.Equal(t, llm.PartText, part.Kind)
	}
}

func TestWaitAgentReturnsAtOnceWhenTypedInputIsQueued(t *testing.T) {
	block := make(chan struct{})
	wait := agent.KernelTool{Spec: llm.ToolSpec{Name: protocol.ToolWaitAgent, Parameters: json.RawMessage(`{}`)}}
	r := start(t, false, []agent.KernelTool{wait},
		step{calls: []llm.Part{call("w1", protocol.ToolWaitAgent, `{}`)}, block: block}, step{text: "ok"})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "start"))
	require.Eventually(t, func() bool { return r.provider.count() == 1 }, waitFor, tick)
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "hurry"))
	close(block)
	r.settled(t, 1)

	require.Empty(t, r.host.toolCalls(), "the kernel is not asked to wait")
	result := r.host.transcript("session")[2]
	require.JSONEq(t, `{"timedOut":false}`, result.Parts[0].Text)
}

func TestForkSnapshotsTurnsBeforeTheForkingReply(t *testing.T) {
	fork := agent.KernelTool{Spec: llm.ToolSpec{Name: protocol.ToolSubagentFork, Parameters: json.RawMessage(`{}`)}, ForkSnapshot: true}
	r := start(t, false, []agent.KernelTool{fork},
		step{text: "one"},
		step{calls: []llm.Part{call("f1", protocol.ToolSubagentFork, `{"description":"review","prompt":"p"}`)}},
		step{text: "forked"})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "a"))
	r.settled(t, 1)
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "b"))
	r.settled(t, 2)

	calls := r.host.toolCalls()
	require.Len(t, calls, 1)
	require.NotEmpty(t, calls[0].ForkSession)
	require.Equal(t, ref, calls[0].Model)
	snapshot := r.host.transcript(calls[0].ForkSession)
	require.Equal(t, []llm.Role{llm.RoleUser, llm.RoleAssistant, llm.RoleUser}, roles(snapshot))
	require.Equal(t, "b", snapshot[2].Text())
	require.Equal(t, "review", r.host.transcript("session")[3].ToolCalls()[0].Label)
}

func TestRootIntroducesItsIdentityOnce(t *testing.T) {
	r := start(t, true, nil)
	require.Eventually(t, func() bool { return len(r.host.transcript("session")) == 1 }, waitFor, tick)
	identity := r.host.transcript("session")[0]
	require.Equal(t, llm.OriginIdentity, identity.Origin)
	require.Equal(t, "You are the root agent.", identity.Text())
}

func TestInboxMessagesStartATurnAndAreAcked(t *testing.T) {
	r := start(t, false, nil, step{text: "noted"})
	r.host.deliver(agent.InboxMessage{Seq: 7, Kind: "notice", Sender: "agent-1", Parts: []string{"finished"}})
	r.settled(t, 1)

	first := r.host.transcript("session")[0]
	require.Equal(t, llm.OriginNotice, first.Origin)
	require.Equal(t, "agent-1", first.Sender)
	require.Equal(t, []int64{7}, r.host.acked)
}

func TestThinkingIsReplayedOnlyToTheModelThatProducedIt(t *testing.T) {
	thought := func(model string) llm.Message {
		return llm.Message{Role: llm.RoleAssistant, Model: model, StopReason: llm.StopEnd, Parts: []llm.Part{
			{Kind: llm.PartThinking, Text: "hmm", ID: "rs_1"}, {Kind: llm.PartText, Text: "answer"},
		}}
	}
	history := []llm.Message{
		llm.UserText(llm.OriginTyped, "", "q1"), thought("other/x"),
		llm.UserText(llm.OriginTyped, "", "q2"), thought(ref),
	}
	r := launch(t, false, nil, history, step{text: "next"})
	r.agent.Submit(llm.UserText(llm.OriginTyped, "", "q3"))
	r.settled(t, 1)

	messages := r.provider.request(0).Messages
	require.Equal(t, []llm.PartKind{llm.PartText}, kinds(messages[1]), "foreign thinking is dropped")
	require.Equal(t, []llm.PartKind{llm.PartThinking, llm.PartText}, kinds(messages[3]))
}

func kinds(message llm.Message) []llm.PartKind {
	out := make([]llm.PartKind, 0, len(message.Parts))
	for _, part := range message.Parts {
		out = append(out, part.Kind)
	}
	return out
}
