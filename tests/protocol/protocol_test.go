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

func TestChildIdentityAddsDepthLimitOnlyAtTheLimit(t *testing.T) {
	below := protocol.ChildIdentity("lead", "agent-1", 1, 2)
	require.True(t, strings.HasPrefix(below, "You are a subagent delegated by agent \"lead\".\nYour name is \"agent-1\"."))
	require.NotContains(t, below, "remaining levels 0")
	at := protocol.ChildIdentity("lead", "agent-1", 1, 1)
	require.Contains(t, at, "Delegation depth for `subagent`: current 1, maximum 1, remaining levels 0.")
	require.Contains(t, at, "Delegation depth for `subagent_fork`: current 1, maximum 1, remaining levels 0.")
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
