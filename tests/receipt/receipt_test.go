package receipt_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/receipt"
)

func names(breakdown receipt.Breakdown) []string {
	out := make([]string, 0, len(breakdown.Categories))
	for _, category := range breakdown.Categories {
		out = append(out, category.Name)
	}
	return out
}

func TestResponsesPayload(t *testing.T) {
	payload := `{
		"instructions": "You are pi.",
		"tools": [{"type": "function", "name": "read"}, {"type": "function", "name": "subagent"}],
		"input": [
			{"role": "user", "content": [{"type": "input_text", "text": "hi"}]},
			{"type": "reasoning", "summary": []},
			{"type": "function_call", "name": "read", "arguments": "{}"},
			{"type": "function_call_output", "output": "file"}
		]
	}`
	breakdown, err := receipt.Analyze([]byte(payload))
	require.NoError(t, err)
	require.Equal(t, "You are pi.", breakdown.System)
	require.Equal(t, []string{"read", "subagent"}, breakdown.ToolNames)
	require.Equal(t, 4, breakdown.Messages)
	require.Equal(t, []string{"system", "tools", "user", "assistant", "reasoning", "tool results"}, names(breakdown))
}

func TestChatCompletionsPayload(t *testing.T) {
	payload := `{
		"messages": [
			{"role": "system", "content": "sys prompt"},
			{"role": "user", "content": "task"},
			{"role": "assistant", "content": "ok", "reasoning_content": "thinking hard"},
			{"role": "tool", "content": "result"}
		],
		"tools": [{"type": "function", "function": {"name": "bash"}}]
	}`
	breakdown, err := receipt.Analyze([]byte(payload))
	require.NoError(t, err)
	require.Equal(t, "sys prompt", breakdown.System)
	require.Equal(t, []string{"bash"}, breakdown.ToolNames)
	require.Contains(t, names(breakdown), "reasoning")
}

func TestRowsScaleToReportedTokens(t *testing.T) {
	breakdown := receipt.Breakdown{
		Categories: []receipt.Category{{Name: "system", Chars: 300}, {Name: "user", Chars: 100}},
		TotalChars: 400,
	}
	rows := receipt.Rows(breakdown, 1000)
	require.Equal(t, int64(750), rows[0].Tokens)
	require.Equal(t, int64(250), rows[1].Tokens)
	estimated := receipt.Rows(breakdown, 0)
	require.Equal(t, int64(75), estimated[0].Tokens)
}

func TestRejectsNonJSON(t *testing.T) {
	_, err := receipt.Analyze([]byte("nope"))
	require.Error(t, err)
}
