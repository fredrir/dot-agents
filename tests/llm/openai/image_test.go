package openai_test

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/llm/openai"
)

func imageRequest(model string) llm.Request {
	tool := llm.ToolResult(llm.Part{ID: "call_1", Name: "read"}, "contents", "", false)
	tool.Parts = append(tool.Parts, llm.ImageURLPart("ignored.jpg", "https://example.com/ignored.jpg"))
	return llm.Request{
		Model: model,
		Messages: []llm.Message{
			llm.UserText(llm.OriginTyped, "", "plain"),
			llm.UserContent(llm.OriginTyped, "",
				llm.Part{Kind: llm.PartText, Text: "what is this?"},
				llm.ImagePart("cat.png", "image/png", png),
				llm.ImageURLPart("dog.jpg", "https://example.com/dog.jpg"),
			),
			{Role: llm.RoleAssistant, Parts: []llm.Part{
				{Kind: llm.PartText, Text: "a cat"},
				llm.ImageURLPart("ignored.jpg", "https://example.com/ignored.jpg"),
			}},
			tool,
		},
	}
}

// png matches the fixture in tests/llm/image_test.go so the expected data URL is stable.
var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func pngDataURL() string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

func rawField(t *testing.T, body []byte, key string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	require.Contains(t, fields, key)
	return string(fields[key])
}

// contentAt returns the decoded content of item index in body[key].
func contentAt(t *testing.T, body []byte, key string, index int) any {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	var items []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(fields[key], &items))
	require.Greater(t, len(items), index)
	var content any
	require.NoError(t, json.Unmarshal(items[index]["content"], &content))
	return content
}

func TestCompletionsEncodesImageParts(t *testing.T) {
	srv := stream(t, completionsPath, finished, done)
	events := collect(t, completionsProvider(srv.URL, openai.Compat{}), imageRequest("vision-test"))
	body := srv.body(t)
	require.Equal(t, body, events[0].Payload)
	require.JSONEq(t, `[
		{"role": "user", "content": "plain"},
		{"role": "user", "content": [
			{"type": "text", "text": "what is this?"},
			{"type": "image_url", "image_url": {"url": "`+pngDataURL()+`"}},
			{"type": "image_url", "image_url": {"url": "https://example.com/dog.jpg"}}
		]},
		{"role": "assistant", "content": "a cat"},
		{"role": "tool", "tool_call_id": "call_1", "content": "contents"}
	]`, rawField(t, body, "messages"))
}

func TestCompletionsKeepsTextOnlyStringContent(t *testing.T) {
	srv := stream(t, completionsPath, finished, done)
	collect(t, completionsProvider(srv.URL, openai.Compat{}), responsesRequest())
	content := contentAt(t, srv.body(t), "messages", 0)
	require.Equal(t, "hi", content)
	require.NotContains(t, string(srv.body(t)), "image_url")
}

func TestCompletionsIgnoresBlankImageParts(t *testing.T) {
	srv := stream(t, completionsPath, finished, done)
	request := llm.Request{Model: "vision-test", Messages: []llm.Message{
		llm.UserContent(llm.OriginTyped, "", llm.Part{Kind: llm.PartText, Text: "hi"}, llm.Part{Kind: llm.PartImage}),
	}}
	collect(t, completionsProvider(srv.URL, openai.Compat{}), request)
	content := contentAt(t, srv.body(t), "messages", 0)
	require.Equal(t, "hi", content)
}

func TestResponsesEncodesImageParts(t *testing.T) {
	srv := stream(t, responsesPath, completed)
	events := collect(t, responsesProvider(srv.URL, openai.Compat{}), imageRequest("vision-test"))
	body := srv.body(t)
	require.Equal(t, body, events[0].Payload)
	require.JSONEq(t, `[
		{"type": "message", "role": "user", "content": "plain"},
		{"type": "message", "role": "user", "content": [
			{"type": "input_text", "text": "what is this?"},
			{"type": "input_image", "image_url": "`+pngDataURL()+`"},
			{"type": "input_image", "image_url": "https://example.com/dog.jpg"}
		]},
		{"type": "message", "role": "assistant", "status": "completed", "content": [
			{"type": "output_text", "text": "a cat", "annotations": []}
		]},
		{"type": "function_call_output", "call_id": "call_1", "output": "contents"}
	]`, rawField(t, body, "input"))
}

func TestResponsesKeepsTextOnlyStringContent(t *testing.T) {
	srv := stream(t, responsesPath, completed)
	collect(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest())
	content := contentAt(t, srv.body(t), "input", 0)
	require.Equal(t, "hi", content)
	require.NotContains(t, string(srv.body(t)), "input_image")
}

func TestResponsesIgnoresBlankImageParts(t *testing.T) {
	srv := stream(t, responsesPath, completed)
	request := llm.Request{Model: "vision-test", Messages: []llm.Message{
		llm.UserContent(llm.OriginTyped, "", llm.Part{Kind: llm.PartText, Text: "hi"}, llm.Part{Kind: llm.PartImage}),
	}}
	collect(t, responsesProvider(srv.URL, openai.Compat{}), request)
	content := contentAt(t, srv.body(t), "input", 0)
	require.Equal(t, "hi", content)
}
