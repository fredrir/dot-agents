package openai_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/llm/openai"
)

const (
	completionsPath = "/chat/completions"
	finished        = `{"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	done            = "[DONE]"
)

func completionsProvider(url string, compat openai.Compat) llm.Provider {
	return openai.NewCompletions(openai.Config{BaseURL: url, APIKey: "key", Compat: compat})
}

func chunk(delta string) string {
	return `{"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":` + delta + `,"finish_reason":null}]}`
}

func TestCompletionsStreamsText(t *testing.T) {
	srv := stream(t, completionsPath,
		chunk(`{"role":"assistant","content":""}`),
		chunk(`{"content":"Hel"}`),
		chunk(`{"content":"lo"}`),
		finished,
		done,
	)
	events := collect(t, completionsProvider(srv.URL, openai.Compat{}), responsesRequest())
	message := final(events)
	require.Equal(t, []string{"Hel", "lo"}, deltas(events, llm.EventText))
	require.Equal(t, "gpt-test", message.Model)
	require.Equal(t, llm.StopEnd, message.StopReason)
	require.Equal(t, []llm.Part{{Kind: llm.PartText, Text: "Hello"}}, message.Parts)
}

func TestCompletionsStreamsThinking(t *testing.T) {
	for _, field := range []string{"reasoning_content", "reasoning"} {
		t.Run(field, func(t *testing.T) {
			srv := stream(t, completionsPath,
				chunk(`{"role":"assistant","content":null,"`+field+`":"Let me"}`),
				chunk(`{"content":null,"`+field+`":" think"}`),
				chunk(`{"content":"Answer","`+field+`":null}`),
				finished,
				done,
			)
			events := collect(t, completionsProvider(srv.URL, openai.Compat{}), responsesRequest())
			require.Equal(t, []string{"Let me", " think"}, deltas(events, llm.EventThinking))
			require.Equal(t, []llm.Part{
				{Kind: llm.PartThinking, Text: "Let me think"},
				{Kind: llm.PartText, Text: "Answer"},
			}, final(events).Parts)
		})
	}
}

func TestCompletionsStreamsToolCalls(t *testing.T) {
	srv := stream(t, completionsPath,
		chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read","arguments":""}}]}`),
		chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":"}}]}`),
		chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"\"a\"}"}}]}`),
		chunk(`{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"read","arguments":"{\"path\":\"b\"}"}}]}`),
		`{"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		done,
	)
	events := collect(t, completionsProvider(srv.URL, openai.Compat{}), responsesRequest())
	require.Equal(t, []string{`{"path":`, `"a"}`, `{"path":"b"}`}, deltas(events, llm.EventToolArguments))
	require.Equal(t, llm.Part{Kind: llm.PartToolCall, ID: "call_1", Name: "read"}, events[1].Part)
	require.Equal(t, llm.StopToolUse, final(events).StopReason)
	require.Equal(t, []llm.Part{
		{Kind: llm.PartToolCall, ID: "call_1", Name: "read", Arguments: `{"path":"a"}`},
		{Kind: llm.PartToolCall, ID: "call_2", Name: "read", Arguments: `{"path":"b"}`},
	}, final(events).Parts)
}

func TestCompletionsMapsUsage(t *testing.T) {
	cases := map[string]struct {
		usage string
		want  llm.Usage
	}{
		"openai": {
			usage: `{"prompt_tokens":100,"completion_tokens":7,"total_tokens":107,"prompt_tokens_details":{"cached_tokens":40}}`,
			want:  llm.Usage{Input: 60, CacheRead: 40, Output: 7},
		},
		"deepseek": {
			usage: `{"prompt_tokens":100,"completion_tokens":7,"total_tokens":107,"prompt_cache_hit_tokens":30,"prompt_cache_miss_tokens":70}`,
			want:  llm.Usage{Input: 70, CacheRead: 30, Output: 7},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := stream(t, completionsPath,
				chunk(`{"content":"cut"}`),
				`{"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"length"}],"usage":null}`,
				`{"id":"c1","object":"chat.completion.chunk","choices":[],"usage":`+tc.usage+`}`,
				done,
			)
			message := final(collect(t, completionsProvider(srv.URL, openai.Compat{}), responsesRequest()))
			require.Equal(t, llm.StopLength, message.StopReason)
			require.Equal(t, &tc.want, message.Usage)
		})
	}
}

func TestCompletionsFailures(t *testing.T) {
	cases := map[string]struct {
		srv   func(t *testing.T) *server
		error string
	}{
		"http": {
			srv: func(t *testing.T) *server {
				t.Helper()
				return failing(t, completionsPath, http.StatusUnauthorized, `{"error":{"message":"invalid api key","type":"authentication_error"}}`)
			},
			error: "401 Unauthorized: invalid api key",
		},
		"stream error": {
			srv: func(t *testing.T) *server {
				t.Helper()
				return stream(t, completionsPath, chunk(`{"content":"par"}`), `{"error":{"message":"upstream timeout","code":504}}`)
			},
			error: "upstream timeout",
		},
		"truncated": {
			srv: func(t *testing.T) *server {
				t.Helper()
				return stream(t, completionsPath, chunk(`{"content":"par"}`), done)
			},
			error: "stream ended early",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			message := final(collect(t, completionsProvider(tc.srv(t).URL, openai.Compat{}), responsesRequest()))
			require.Equal(t, llm.StopError, message.StopReason)
			require.Equal(t, tc.error, message.Error)
		})
	}
}

func TestCompletionsCancelAborts(t *testing.T) {
	srv := hanging(t, completionsPath, chunk(`{"content":"partial"}`))
	message := final(cancelAfterFirstDelta(t, completionsProvider(srv.URL, openai.Compat{}), responsesRequest()))
	require.Equal(t, llm.StopAborted, message.StopReason)
	require.Empty(t, message.Error)
	require.Equal(t, []llm.Part{{Kind: llm.PartText, Text: "partial"}}, message.Parts)
}

func TestCompletionsEncodesRequest(t *testing.T) {
	srv := stream(t, completionsPath, finished, done)
	events := collect(t, completionsProvider(srv.URL, openai.Compat{ReasoningContent: true}), conversation("deepseek-test"))
	body := srv.body(t)
	require.Equal(t, body, events[0].Payload)
	require.JSONEq(t, `{
		"model": "deepseek-test",
		"stream": true,
		"stream_options": {"include_usage": true},
		"max_completion_tokens": 1000,
		"reasoning_effort": "high",
		"tools": [{"type": "function", "function": {
			"name": "read", "description": "Read a file", "strict": false,
			"parameters": {"type": "object", "properties": {"path": {"type": "string"}}, "required": ["path"]}
		}}],
		"messages": [
			{"role": "system", "content": "be brief"},
			{"role": "user", "content": "read a"},
			{
				"role": "assistant", "content": "reading", "reasoning_content": "need a\nunsigned",
				"tool_calls": [
					{"id": "call_1", "type": "function", "function": {"name": "read", "arguments": "{\"path\":\"a\"}"}},
					{"id": "call_2", "type": "function", "function": {"name": "read", "arguments": "{\"path\":\"b\"}"}}
				]
			},
			{"role": "tool", "tool_call_id": "call_1", "content": "contents"},
			{"role": "tool", "tool_call_id": "call_2", "content": "error: missing"},
			{"role": "user", "content": "thanks"}
		]
	}`, string(body))
}

func TestCompletionsCompatFlags(t *testing.T) {
	srv := stream(t, completionsPath, finished, done)
	collect(t, completionsProvider(srv.URL, openai.Compat{MaxTokens: true}), conversation("m"))
	body := decode(t, srv.body(t))
	require.InDelta(t, 1000, body["max_tokens"], 0)
	require.NotContains(t, body, "max_completion_tokens")
	assistant := body["messages"].([]any)[2].(map[string]any)
	require.Equal(t, "assistant", assistant["role"])
	require.NotContains(t, assistant, "reasoning_content")
}
