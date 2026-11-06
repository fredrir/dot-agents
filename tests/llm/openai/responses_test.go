package openai_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/llm/openai"
)

const (
	responsesPath = "/responses"
	completed     = `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[],` +
		`"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":40},"output_tokens":7,"total_tokens":107}}}`
)

func responsesProvider(url string, compat openai.Compat) llm.Provider {
	return openai.NewResponses(openai.Config{BaseURL: url, APIKey: "key", Compat: compat})
}

func responsesRequest() llm.Request {
	return llm.Request{Model: "gpt-test", Messages: []llm.Message{llm.UserText(llm.OriginTyped, "", "hi")}}
}

func TestResponsesStreamsText(t *testing.T) {
	srv := stream(t, responsesPath,
		`{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"Hel"}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"lo"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		completed,
	)
	events := collect(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest())
	message := final(events)
	require.Equal(t, []string{"Hel", "lo"}, deltas(events, llm.EventText))
	require.Equal(t, llm.RoleAssistant, message.Role)
	require.Equal(t, "gpt-test", message.Model)
	require.Equal(t, llm.StopEnd, message.StopReason)
	require.Equal(t, []llm.Part{{Kind: llm.PartText, Text: "Hello"}}, message.Parts)
}

func TestResponsesStreamsThinking(t *testing.T) {
	srv := stream(t, responsesPath,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`{"type":"response.reasoning_summary_part.added","item_id":"rs_1","output_index":0,"summary_index":0}`,
		`{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"Plan"}`,
		`{"type":"response.reasoning_summary_part.added","item_id":"rs_1","output_index":0,"summary_index":1}`,
		`{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":1,"delta":"Act"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc_1"}}`,
		`{"type":"response.output_item.added","output_index":1,"item":{"type":"reasoning","id":"rs_2","summary":[]}}`,
		`{"type":"response.reasoning_text.delta","item_id":"rs_2","output_index":1,"content_index":0,"delta":"raw"}`,
		`{"type":"response.output_item.done","output_index":1,"item":{"type":"reasoning","id":"rs_2","summary":[]}}`,
		`{"type":"response.output_text.delta","output_index":2,"content_index":0,"item_id":"msg_1","delta":"done"}`,
		completed,
	)
	events := collect(t, responsesProvider(srv.URL, openai.Compat{EncryptedReasoning: true}), responsesRequest())
	require.Equal(t, []string{"Plan", "\n\n", "Act", "raw"}, deltas(events, llm.EventThinking))
	require.Equal(t, []llm.Part{
		{Kind: llm.PartThinking, Text: "Plan\n\nAct", ID: "rs_1", Signature: "enc_1"},
		{Kind: llm.PartThinking, Text: "raw", ID: "rs_2"},
		{Kind: llm.PartText, Text: "done"},
	}, final(events).Parts)
}

func TestResponsesStreamsToolCall(t *testing.T) {
	srv := stream(t, responsesPath,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"path\":"}`,
		`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"\"a\"}"}`,
		`{"type":"response.function_call_arguments.done","item_id":"fc_1","output_index":0,"arguments":"{\"path\":\"a\"}"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read","arguments":"{\"path\":\"a\"}"}}`,
		completed,
	)
	events := collect(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest())
	call := llm.Part{Kind: llm.PartToolCall, ID: "call_1", Name: "read", Arguments: `{"path":"a"}`}
	require.Equal(t, []string{`{"path":`, `"a"}`}, deltas(events, llm.EventToolArguments))
	require.Equal(t, llm.Part{Kind: llm.PartToolCall, ID: "call_1", Name: "read"}, events[1].Part)
	require.Equal(t, llm.StopToolUse, final(events).StopReason)
	require.Equal(t, []llm.Part{call}, final(events).Parts)
}

func TestResponsesMapsUsage(t *testing.T) {
	srv := stream(t, responsesPath,
		`{"type":"response.output_text.delta","item_id":"msg_1","delta":"cut"}`,
		`{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[],`+
			`"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":40,"cache_write_tokens":10},"output_tokens":7,"total_tokens":107}}}`,
	)
	message := final(collect(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest()))
	require.Equal(t, llm.StopLength, message.StopReason)
	require.Equal(t, &llm.Usage{Input: 50, CacheRead: 40, CacheWrite: 10, Output: 7}, message.Usage)
}

func TestResponsesFailures(t *testing.T) {
	cases := map[string]struct {
		srv   func(t *testing.T) *server
		error string
	}{
		"http": {
			srv: func(t *testing.T) *server {
				t.Helper()
				return failing(t, responsesPath, http.StatusBadRequest, `{"error":{"message":"unknown model","type":"invalid_request_error"}}`)
			},
			error: "400 Bad Request: unknown model",
		},
		"failed event": {
			srv: func(t *testing.T) *server {
				t.Helper()
				return stream(t, responsesPath, `{"type":"response.failed","response":{"id":"resp_1","status":"failed","output":[],"error":{"code":"server_error","message":"overloaded"}}}`)
			},
			error: "overloaded",
		},
		"error event": {
			srv: func(t *testing.T) *server {
				t.Helper()
				return stream(t, responsesPath, `{"type":"error","code":"rate_limit_exceeded","message":"slow down"}`)
			},
			error: "slow down",
		},
		"truncated": {
			srv: func(t *testing.T) *server {
				t.Helper()
				return stream(t, responsesPath, `{"type":"response.output_text.delta","item_id":"msg_1","delta":"par"}`)
			},
			error: "stream ended early",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			message := final(collect(t, responsesProvider(tc.srv(t).URL, openai.Compat{}), responsesRequest()))
			require.Equal(t, llm.StopError, message.StopReason)
			require.Equal(t, tc.error, message.Error)
		})
	}
}

func TestResponsesCancelAborts(t *testing.T) {
	srv := hanging(t, responsesPath, `{"type":"response.output_text.delta","item_id":"msg_1","delta":"partial"}`)
	message := final(cancelAfterFirstDelta(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest()))
	require.Equal(t, llm.StopAborted, message.StopReason)
	require.Empty(t, message.Error)
	require.Equal(t, []llm.Part{{Kind: llm.PartText, Text: "partial"}}, message.Parts)
}

func TestResponsesEncodesRequest(t *testing.T) {
	srv := stream(t, responsesPath, completed)
	events := collect(t, responsesProvider(srv.URL, openai.Compat{EncryptedReasoning: true}), conversation("gpt-test"))
	body := srv.body(t)
	require.Equal(t, body, events[0].Payload)
	require.JSONEq(t, `{
		"model": "gpt-test",
		"instructions": "be brief",
		"store": false,
		"stream": true,
		"max_output_tokens": 1000,
		"reasoning": {"effort": "high", "summary": "auto"},
		"include": ["reasoning.encrypted_content"],
		"tools": [{
			"type": "function", "name": "read", "description": "Read a file", "strict": false,
			"parameters": {"type": "object", "properties": {"path": {"type": "string"}}, "required": ["path"]}
		}],
		"input": [
			{"type": "message", "role": "user", "content": "read a"},
			{"type": "reasoning", "id": "rs_1", "summary": [{"type": "summary_text", "text": "need a"}], "encrypted_content": "enc_1"},
			{"type": "message", "role": "assistant", "status": "completed", "content": [{"type": "output_text", "text": "reading", "annotations": []}]},
			{"type": "function_call", "call_id": "call_1", "name": "read", "arguments": "{\"path\":\"a\"}"},
			{"type": "function_call", "call_id": "call_2", "name": "read", "arguments": "{\"path\":\"b\"}"},
			{"type": "function_call_output", "call_id": "call_1", "output": "contents"},
			{"type": "function_call_output", "call_id": "call_2", "output": "error: missing"},
			{"type": "message", "role": "user", "content": "thanks"}
		]
	}`, string(body))
}

func TestResponsesOmitsEncryptedReasoningByDefault(t *testing.T) {
	srv := stream(t, responsesPath, completed)
	collect(t, responsesProvider(srv.URL, openai.Compat{}), conversation("gpt-test"))
	var body struct {
		Include []string          `json:"include"`
		Input   []json.RawMessage `json:"input"`
	}
	require.NoError(t, json.Unmarshal(srv.body(t), &body))
	require.Nil(t, body.Include)
	require.JSONEq(t, `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"need a"}]}`, string(body.Input[1]))
}

func conversation(model string) llm.Request {
	return llm.Request{
		Model:     model,
		System:    "be brief",
		Effort:    "high",
		MaxTokens: 1000,
		Tools:     []llm.ToolSpec{readTool},
		Messages: []llm.Message{
			llm.UserText(llm.OriginTask, "lead", "read a"),
			{Role: llm.RoleAssistant, Parts: []llm.Part{
				{Kind: llm.PartThinking, Text: "need a", ID: "rs_1", Signature: "enc_1"},
				{Kind: llm.PartThinking, Text: "unsigned"},
				{Kind: llm.PartText, Text: "reading"},
				{Kind: llm.PartToolCall, ID: "call_1", Name: "read", Arguments: `{"path":"a"}`},
				{Kind: llm.PartToolCall, ID: "call_2", Name: "read", Arguments: `{"path":"b"}`},
			}},
			llm.ToolResult(llm.Part{ID: "call_1", Name: "read"}, "contents", "", false),
			llm.ToolResult(llm.Part{ID: "call_2", Name: "read"}, "missing", "", true),
			llm.UserText(llm.OriginTyped, "", "thanks"),
		},
	}
}
