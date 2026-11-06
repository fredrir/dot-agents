package receipt

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	CategorySystem      = "system"
	CategoryTools       = "tools"
	CategoryUser        = "user"
	CategoryAssistant   = "assistant"
	CategoryReasoning   = "reasoning"
	CategoryToolResults = "tool results"
	CategoryOther       = "other"
	charsPerToken       = 4
)

var categoryOrder = []string{
	CategorySystem, CategoryTools, CategoryUser, CategoryAssistant, CategoryReasoning, CategoryToolResults, CategoryOther,
}

type Category struct {
	Name  string `json:"name"`
	Chars int64  `json:"chars"`
}

type ContextFile struct {
	Path  string `json:"path"`
	Chars int64  `json:"chars"`
}

type Breakdown struct {
	Categories []Category `json:"categories"`
	System     string     `json:"system"`
	ToolNames  []string   `json:"toolNames"`
	Messages   int        `json:"messages"`
	TotalChars int64      `json:"totalChars"`
}

type Row struct {
	Name   string
	Chars  int64
	Tokens int64
}

func Analyze(payload []byte) (Breakdown, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(payload, &root); err != nil {
		return Breakdown{}, fmt.Errorf("payload: %w", err)
	}
	chars := map[string]int64{}
	var system []string
	add := func(category string, raw json.RawMessage) { chars[category] += int64(len(raw)) }
	for _, key := range []string{"instructions", "system"} {
		if raw, ok := root[key]; ok {
			add(CategorySystem, raw)
			system = append(system, textOf(raw))
		}
	}
	breakdown := Breakdown{}
	if raw, ok := root["tools"]; ok {
		add(CategoryTools, raw)
		breakdown.ToolNames = toolNames(raw)
	}
	for _, key := range []string{"messages", "input"} {
		var items []json.RawMessage
		if json.Unmarshal(root[key], &items) != nil {
			continue
		}
		breakdown.Messages += len(items)
		for _, item := range items {
			category, reasoning, text := classify(item)
			if category == CategorySystem {
				system = append(system, text)
			}
			chars[CategoryReasoning] += reasoning
			chars[category] += int64(len(item)) - reasoning
		}
	}
	for _, name := range categoryOrder {
		if chars[name] > 0 {
			breakdown.Categories = append(breakdown.Categories, Category{Name: name, Chars: chars[name]})
			breakdown.TotalChars += chars[name]
		}
	}
	breakdown.System = strings.Join(system, "\n\n")
	return breakdown, nil
}

type item struct {
	Role             string          `json:"role"`
	Type             string          `json:"type"`
	Content          json.RawMessage `json:"content"`
	ReasoningContent json.RawMessage `json:"reasoning_content"`
}

func classify(raw json.RawMessage) (string, int64, string) {
	var it item
	if json.Unmarshal(raw, &it) != nil {
		return CategoryOther, 0, ""
	}
	reasoning := int64(len(it.ReasoningContent))
	switch {
	case it.Type == "reasoning":
		return CategoryReasoning, 0, ""
	case it.Type == "function_call":
		return CategoryAssistant, reasoning, ""
	case it.Type == "function_call_output", it.Role == "tool":
		return CategoryToolResults, reasoning, ""
	case it.Role == "system", it.Role == "developer":
		return CategorySystem, reasoning, textOf(it.Content)
	case it.Role == "user":
		if hasToolResult(it.Content) {
			return CategoryToolResults, reasoning, ""
		}
		return CategoryUser, reasoning, ""
	case it.Role == "assistant":
		return CategoryAssistant, reasoning, ""
	default:
		return CategoryOther, reasoning, ""
	}
}

func hasToolResult(raw json.RawMessage) bool {
	var blocks []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return false
	}
	for _, block := range blocks {
		if block.Type == "tool_result" {
			return true
		}
	}
	return false
}

func textOf(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func toolNames(raw json.RawMessage) []string {
	var tools []struct {
		Name     string `json:"name"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &tools) != nil {
		return nil
	}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		if tool.Name != "" {
			names = append(names, tool.Name)
		} else if tool.Function.Name != "" {
			names = append(names, tool.Function.Name)
		}
	}
	return names
}

// Rows scales character counts to the provider-reported input tokens when known, else estimates them.
func Rows(breakdown Breakdown, inputTokens int64) []Row {
	rows := make([]Row, 0, len(breakdown.Categories))
	for _, category := range breakdown.Categories {
		tokens := category.Chars / charsPerToken
		if inputTokens > 0 && breakdown.TotalChars > 0 {
			tokens = inputTokens * category.Chars / breakdown.TotalChars
		}
		rows = append(rows, Row{Name: category.Name, Chars: category.Chars, Tokens: tokens})
	}
	return rows
}
