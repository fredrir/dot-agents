package protocol_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/protocol"
)

func TestToolSchemasAreValidObjects(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range protocol.Tools() {
		require.False(t, seen[tool.Name], "duplicate tool %s", tool.Name)
		seen[tool.Name] = true
		var params map[string]any
		require.NoError(t, json.Unmarshal(tool.Parameters, &params), tool.Name)
		require.Equal(t, "object", params["type"], tool.Name)
		require.True(t, json.Valid(tool.Output), tool.Name)
		require.NotEmpty(t, tool.Description, tool.Name)
	}
	for _, name := range []string{
		"subagent", "subagent_fork", "send_message", "wait_agent", "list_agents", "interrupt_agent",
		"team_task_create", "team_task_list", "team_task_get", "team_task_update", "pin", "unpin", "answer_dialog",
	} {
		require.True(t, seen[name], name)
	}
}

func TestOnlyForkNeedsSnapshot(t *testing.T) {
	for _, tool := range protocol.Tools() {
		require.Equal(t, tool.Name == protocol.ToolSubagentFork, tool.ForkSnapshot, tool.Name)
	}
}

func TestRequiredParameters(t *testing.T) {
	for _, tool := range protocol.Tools() {
		if tool.Name != protocol.ToolTaskUpdate {
			continue
		}
		var params struct {
			Required []string `json:"required"`
		}
		require.NoError(t, json.Unmarshal(tool.Parameters, &params))
		require.ElementsMatch(t, []string{"task_id", "expected_revision", "action"}, params.Required)
	}
}

func TestSystemPromptNamesBothDelegationTools(t *testing.T) {
	prompt := protocol.SystemPrompt()
	require.True(t, strings.HasPrefix(prompt, "Start independent delegations with `subagent` or `subagent_fork` together"))
	require.Contains(t, prompt, "A shared task board is available in this session.")
}

func TestLeafSystemPromptKeepsTeamPolicyWithoutDelegationGuidance(t *testing.T) {
	leaf := protocol.SystemPromptFor(false)
	require.Equal(t, protocol.SystemPromptFor(true), protocol.SystemPrompt(), "the default prompt allows delegation")
	require.NotContains(t, leaf, "Start independent delegations")
	require.Contains(t, leaf, "A shared task board is available in this session.")
}

func TestToolsForRemovesDelegationAtTheDepthLimit(t *testing.T) {
	root := toolNames(protocol.ToolsFor(0, 1))
	require.Contains(t, root, protocol.ToolSubagent)
	require.Contains(t, root, protocol.ToolSubagentFork)
	require.Contains(t, root, protocol.ToolSendMessage)

	leaf := toolNames(protocol.ToolsFor(1, 1))
	require.NotContains(t, leaf, protocol.ToolSubagent)
	require.NotContains(t, leaf, protocol.ToolSubagentFork)
	require.Contains(t, leaf, protocol.ToolSendMessage, "a leaf can still report to its parent")
	require.Contains(t, leaf, protocol.ToolTaskList)

	rootAtZero := toolNames(protocol.ToolsFor(0, 0))
	require.NotContains(t, rootAtZero, protocol.ToolSubagent, "maxDepth 0 makes even the root a leaf")

	resp := toolNames(protocol.ResponderTools())
	require.Equal(t, []string{protocol.ToolAnswerDialog}, resp)
}

func toolNames(tools []protocol.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestChildIdentityDoesNotRepeatTheDepthLimit(t *testing.T) {
	identity := protocol.ChildIdentity("lead", "agent-1")
	require.True(t, strings.HasPrefix(identity, "You are a subagent delegated by agent \"lead\".\nYour name is \"agent-1\"."))
	require.NotContains(t, identity, "remaining levels 0")
	require.NotContains(t, identity, "Delegation depth for")
	require.Contains(t, identity, "send_message")
}

func TestSettlementWording(t *testing.T) {
	require.Equal(t, []string{
		"Background subagent agent-1 finished and will do no further work unless you send it more.",
		"Its closing message:", "done",
	}, protocol.Settlement("agent-1", domain.StopCompleted, "done", false, ""))
	require.Equal(t, []string{
		"Background subagent agent-1 failed before it finished.", "It left no closing message.", "boom",
	}, protocol.Settlement("agent-1", domain.StopError, "", false, "boom"))
	require.Equal(t,
		"It sent you a message just before finishing, so its closing message is omitted.",
		protocol.Settlement("agent-1", domain.StopCompleted, "done", true, "")[1])
}

func TestAgentMessage(t *testing.T) {
	require.Equal(t, []string{"Agent agent-1 sent a message: hi"}, protocol.AgentMessage("agent-1", "hi"))
}

func TestCompactionMarkerCarriesIdentityAndPins(t *testing.T) {
	marker := protocol.CompactionMarker("IDENTITY", 1234, "/s.jsonl", []protocol.Pin{{ID: 7, Text: "keep tests green"}})
	require.True(t, strings.HasPrefix(marker, "IDENTITY\n\nYour context was compacted (1234 tokens summarized)."))
	require.Contains(t, marker, "/s.jsonl")
	require.True(t, strings.HasSuffix(marker, "Pinned context:\n[pin 7] keep tests green"))
}
