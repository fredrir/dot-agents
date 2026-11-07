package openai

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strconv"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/respjson"
	"github.com/openai/openai-go/v3/shared"

	"github.com/fredrir/dot-agents/internal/llm"
)

const (
	textKey     = "text"
	thinkingKey = "thinking"
)

type completionsProvider struct {
	service sdk.ChatCompletionService
	compat  Compat
}

func NewCompletions(cfg Config) llm.Provider {
	return completionsProvider{service: sdk.NewChatCompletionService(options(cfg)...), compat: cfg.Compat}
}

func (p completionsProvider) Stream(ctx context.Context, req llm.Request) iter.Seq[llm.Event] {
	return func(yield func(llm.Event) bool) {
		b := llm.NewBuilder(req.Model, yield)
		state := completionsState{b: b}
		run(ctx, b, p.service.NewStreaming, p.params(req), state.handle, &state.outcome)
	}
}

func (p completionsProvider) params(req llm.Request) sdk.ChatCompletionNewParams {
	params := sdk.ChatCompletionNewParams{
		Model:         req.Model,
		Messages:      p.messages(req),
		StreamOptions: sdk.ChatCompletionStreamOptionsParam{IncludeUsage: sdk.Bool(true)},
	}
	for _, spec := range req.Tools {
		params.Tools = append(params.Tools, completionsTool(spec))
	}
	if reasoningOn(req.Effort) {
		params.ReasoningEffort = shared.ReasoningEffort(req.Effort)
	}
	if req.MaxTokens > 0 {
		if p.compat.MaxTokens {
			params.MaxTokens = sdk.Int(req.MaxTokens)
		} else {
			params.MaxCompletionTokens = sdk.Int(req.MaxTokens)
		}
	}
	params.SetExtraFields(map[string]any{"stream": true})
	return params
}

func completionsTool(spec llm.ToolSpec) sdk.ChatCompletionToolUnionParam {
	function := shared.FunctionDefinitionParam{Name: spec.Name, Strict: sdk.Bool(false)}
	if spec.Description != "" {
		function.Description = sdk.String(spec.Description)
	}
	function.SetExtraFields(map[string]any{"parameters": schema(spec.Parameters)})
	return sdk.ChatCompletionToolUnionParam{OfFunction: &sdk.ChatCompletionFunctionToolParam{Function: function}}
}

func (p completionsProvider) messages(req llm.Request) []sdk.ChatCompletionMessageParamUnion {
	var messages []sdk.ChatCompletionMessageParamUnion
	if req.System != "" {
		messages = append(messages, sdk.SystemMessage(req.System))
	}
	for _, message := range req.Messages {
		switch message.Role {
		case llm.RoleUser:
			messages = append(messages, completionsUser(message.Parts))
		case llm.RoleAssistant:
			if assistant, ok := p.assistant(message.Parts); ok {
				messages = append(messages, assistant)
			}
		case llm.RoleTool:
			for _, part := range message.Parts {
				if part.Kind == llm.PartToolResult {
					messages = append(messages, sdk.ToolMessage(toolOutput(part), part.ID))
				}
			}
		}
	}
	return messages
}

// completionsUser keeps the string content form for text-only parts, so plain
// prompts serialize exactly as before; images switch to the content array form.
func completionsUser(parts []llm.Part) sdk.ChatCompletionMessageParamUnion {
	if !hasImage(parts) {
		return sdk.UserMessage(joined(parts, llm.PartText))
	}
	var content []sdk.ChatCompletionContentPartUnionParam
	for _, part := range parts {
		switch {
		case part.Kind == llm.PartText && part.Text != "":
			content = append(content, sdk.ChatCompletionContentPartUnionParam{
				OfText: &sdk.ChatCompletionContentPartTextParam{Text: part.Text},
			})
		case part.Kind == llm.PartImage && part.Text != "":
			content = append(content, sdk.ChatCompletionContentPartUnionParam{
				OfImageURL: &sdk.ChatCompletionContentPartImageParam{
					ImageURL: sdk.ChatCompletionContentPartImageImageURLParam{URL: part.Text},
				},
			})
		}
	}
	return sdk.UserMessage(content)
}

func (p completionsProvider) assistant(parts []llm.Part) (sdk.ChatCompletionMessageParamUnion, bool) {
	var assistant sdk.ChatCompletionAssistantMessageParam
	text := joined(parts, llm.PartText)
	if text != "" {
		assistant.Content.OfString = sdk.String(text)
	}
	for _, part := range parts {
		if part.Kind == llm.PartToolCall {
			assistant.ToolCalls = append(assistant.ToolCalls, sdk.ChatCompletionMessageToolCallUnionParam{
				OfFunction: &sdk.ChatCompletionMessageFunctionToolCallParam{
					ID:       part.ID,
					Function: sdk.ChatCompletionMessageFunctionToolCallFunctionParam{Name: part.Name, Arguments: part.Arguments},
				},
			})
		}
	}
	if text == "" && len(assistant.ToolCalls) == 0 {
		return sdk.ChatCompletionMessageParamUnion{}, false
	}
	if thinking := joined(parts, llm.PartThinking); p.compat.ReasoningContent && thinking != "" {
		assistant.SetExtraFields(map[string]any{"reasoning_content": thinking})
	}
	return sdk.ChatCompletionMessageParamUnion{OfAssistant: &assistant}, true
}

type completionsState struct {
	b *llm.Builder
	outcome
}

func (s *completionsState) handle(chunk sdk.ChatCompletionChunk) error {
	if chunk.JSON.Usage.Valid() {
		s.usage = completionsUsage(chunk.Usage)
	}
	for _, choice := range chunk.Choices {
		delta := choice.Delta
		s.b.Thinking(thinkingKey, reasoningDelta(delta.JSON.ExtraFields))
		s.b.Text(textKey, delta.Content)
		s.b.Text(textKey, delta.Refusal)
		for _, call := range delta.ToolCalls {
			key := "tool:" + strconv.FormatInt(call.Index, 10)
			s.b.ToolCall(key, call.ID, call.Function.Name)
			s.b.Arguments(key, call.Function.Arguments)
		}
		if choice.FinishReason == "content_filter" {
			return errors.New("content filtered")
		}
		if choice.FinishReason != "" {
			s.stop = completionsStop(choice.FinishReason)
		}
	}
	return nil
}

func completionsStop(reason string) llm.StopReason {
	switch reason {
	case "length":
		return llm.StopLength
	case "tool_calls", "function_call":
		return llm.StopToolUse
	default:
		return llm.StopEnd
	}
}

func reasoningDelta(fields map[string]respjson.Field) string {
	for _, key := range []string{"reasoning_content", "reasoning"} {
		var text string
		if json.Unmarshal([]byte(fields[key].Raw()), &text) == nil && text != "" {
			return text
		}
	}
	return ""
}

func completionsUsage(u sdk.CompletionUsage) *llm.Usage {
	cached := u.PromptTokensDetails.CachedTokens
	if cached == 0 {
		// DeepSeek reports cache hits outside prompt_tokens_details.
		_ = json.Unmarshal([]byte(u.JSON.ExtraFields["prompt_cache_hit_tokens"].Raw()), &cached)
	}
	return usage(u.PromptTokens, cached, u.PromptTokensDetails.CacheWriteTokens, u.CompletionTokens)
}
