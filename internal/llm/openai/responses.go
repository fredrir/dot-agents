package openai

import (
	"cmp"
	"context"
	"errors"
	"iter"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/fredrir/dot-agents/internal/llm"
)

type responsesProvider struct {
	service responses.ResponseService
	compat  Compat
}

func NewResponses(cfg Config) llm.Provider {
	return responsesProvider{service: responses.NewResponseService(options(cfg)...), compat: cfg.Compat}
}

func (p responsesProvider) Stream(ctx context.Context, req llm.Request) iter.Seq[llm.Event] {
	return func(yield func(llm.Event) bool) {
		b := llm.NewBuilder(req.Model, yield)
		state := responsesState{b: b}
		run(ctx, b, p.service.NewStreaming, p.params(req), state.handle, &state.outcome)
	}
}

func (p responsesProvider) params(req llm.Request) responses.ResponseNewParams {
	params := responses.ResponseNewParams{
		Model: req.Model,
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: p.input(req.Messages)},
		Store: sdk.Bool(false),
	}
	if req.System != "" {
		params.Instructions = sdk.String(req.System)
	}
	for _, spec := range req.Tools {
		params.Tools = append(params.Tools, responsesTool(spec))
	}
	if reasoningOn(req.Effort) {
		params.Reasoning = shared.ReasoningParam{Effort: shared.ReasoningEffort(req.Effort), Summary: shared.ReasoningSummaryAuto}
	}
	if req.MaxTokens > 0 {
		params.MaxOutputTokens = sdk.Int(req.MaxTokens)
	}
	if p.compat.EncryptedReasoning {
		params.Include = []responses.ResponseIncludable{responses.ResponseIncludableReasoningEncryptedContent}
	}
	params.SetExtraFields(map[string]any{"stream": true})
	return params
}

func responsesTool(spec llm.ToolSpec) responses.ToolUnionParam {
	tool := responses.FunctionToolParam{Name: spec.Name, Strict: sdk.Bool(false)}
	if spec.Description != "" {
		tool.Description = sdk.String(spec.Description)
	}
	tool.SetExtraFields(map[string]any{"parameters": schema(spec.Parameters)})
	return responses.ToolUnionParam{OfFunction: &tool}
}

func (p responsesProvider) input(messages []llm.Message) responses.ResponseInputParam {
	var items responses.ResponseInputParam
	for _, message := range messages {
		switch message.Role {
		case llm.RoleUser:
			items = append(items, responses.ResponseInputItemUnionParam{OfMessage: responsesUser(message.Parts)})
		case llm.RoleAssistant:
			items = append(items, p.assistant(message.Parts)...)
		case llm.RoleTool:
			for _, part := range message.Parts {
				if part.Kind == llm.PartToolResult {
					items = append(items, responses.ResponseInputItemUnionParam{OfFunctionCallOutput: &responses.ResponseInputItemFunctionCallOutputParam{
						CallID: sdk.String(part.ID),
						Output: responses.ResponseInputItemFunctionCallOutputOutputUnionParam{OfString: sdk.String(toolOutput(part))},
					}})
				}
			}
		}
	}
	return items
}

// responsesUser keeps the string content form for text-only parts, so plain
// prompts serialize exactly as before; images switch to the input content list.
func responsesUser(parts []llm.Part) *responses.EasyInputMessageParam {
	message := &responses.EasyInputMessageParam{
		Type:    responses.EasyInputMessageTypeMessage,
		Role:    responses.EasyInputMessageRoleUser,
		Content: responses.EasyInputMessageContentUnionParam{OfString: sdk.String(joined(parts, llm.PartText))},
	}
	if !hasImage(parts) {
		return message
	}
	var content responses.ResponseInputMessageContentListParam
	for _, part := range parts {
		switch {
		case part.Kind == llm.PartText && part.Text != "":
			content = append(content, responses.ResponseInputContentUnionParam{
				OfInputText: &responses.ResponseInputTextParam{Text: part.Text},
			})
		case part.Kind == llm.PartImage && part.Text != "":
			content = append(content, responses.ResponseInputContentUnionParam{
				OfInputImage: &responses.ResponseInputImageParam{ImageURL: sdk.String(part.Text)},
			})
		}
	}
	message.Content = responses.EasyInputMessageContentUnionParam{OfInputItemContentList: content}
	return message
}

func (p responsesProvider) assistant(parts []llm.Part) []responses.ResponseInputItemUnionParam {
	var items []responses.ResponseInputItemUnionParam
	for _, part := range parts {
		switch {
		case part.Kind == llm.PartText && part.Text != "":
			items = append(items, responses.ResponseInputItemUnionParam{OfOutputMessage: &responses.ResponseOutputMessageParam{
				Status: responses.ResponseOutputMessageStatusCompleted,
				Content: []responses.ResponseOutputMessageContentUnionParam{{OfOutputText: &responses.ResponseOutputTextParam{
					Text:        part.Text,
					Annotations: []responses.ResponseOutputTextAnnotationUnionParam{},
				}}},
			}})
		case part.Kind == llm.PartThinking && part.ID != "":
			items = append(items, responses.ResponseInputItemUnionParam{OfReasoning: p.reasoning(part)})
		case part.Kind == llm.PartToolCall:
			items = append(items, responses.ResponseInputItemParamOfFunctionCall(part.Arguments, part.ID, part.Name))
		}
	}
	return items
}

func (p responsesProvider) reasoning(part llm.Part) *responses.ResponseReasoningItemParam {
	reasoning := responses.ResponseReasoningItemParam{ID: part.ID, Summary: []responses.ResponseReasoningItemSummaryParam{}}
	if part.Text != "" {
		reasoning.Summary = append(reasoning.Summary, responses.ResponseReasoningItemSummaryParam{Text: part.Text})
	}
	if p.compat.EncryptedReasoning && part.Signature != "" {
		reasoning.EncryptedContent = sdk.String(part.Signature)
	}
	return &reasoning
}

type responsesState struct {
	b *llm.Builder
	outcome
}

func (s *responsesState) handle(event responses.ResponseStreamEventUnion) error {
	switch event.Type {
	case "response.output_item.added", "response.output_item.done":
		s.item(event.Item)
	case "response.output_text.delta", "response.refusal.delta":
		s.b.Text(messageKey(event.ItemID), event.Delta)
	case "response.reasoning_summary_part.added":
		if event.SummaryIndex > 0 {
			s.b.Thinking(reasoningKey(event.ItemID), "\n\n")
		}
	case "response.reasoning_text.delta", "response.reasoning_summary_text.delta":
		s.b.Thinking(reasoningKey(event.ItemID), event.Delta)
	case "response.function_call_arguments.delta":
		s.b.Arguments(callKey(event.ItemID), event.Delta)
	case "response.function_call_arguments.done":
		s.arguments(callKey(event.ItemID), event.Arguments)
	case "response.completed", "response.incomplete":
		s.complete(event.Response)
	case "response.failed":
		return errors.New(errorText(cmp.Or(event.Response.Error.Message, "response failed")))
	case "error":
		return errors.New(errorText(cmp.Or(event.Message, event.Code, "stream error")))
	}
	return nil
}

func (s *responsesState) item(item responses.ResponseOutputItemUnion) {
	switch item.Type {
	case "function_call":
		call := item.AsFunctionCall()
		s.b.ToolCall(callKey(call.ID), call.CallID, call.Name)
		s.arguments(callKey(call.ID), call.Arguments)
	case "reasoning":
		s.b.Signature(reasoningKey(item.ID), item.ID, item.EncryptedContent)
	}
}

func (s *responsesState) arguments(key, arguments string) {
	if arguments != "" {
		s.b.SetArguments(key, arguments)
	}
}

func (s *responsesState) complete(response responses.Response) {
	s.stop = llm.StopEnd
	if response.Status == responses.ResponseStatusIncomplete {
		s.stop = llm.StopLength
	}
	if response.JSON.Usage.Valid() {
		u := response.Usage
		s.usage = usage(u.InputTokens, u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens, u.OutputTokens)
	}
}

func messageKey(id string) string   { return "message:" + id }
func reasoningKey(id string) string { return "reasoning:" + id }
func callKey(id string) string      { return "call:" + id }
