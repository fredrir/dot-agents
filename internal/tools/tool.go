package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/llm"
)

type Result struct {
	Text    string
	Summary string
	IsError bool
}

type Tool interface {
	Spec() llm.ToolSpec
	Label(args json.RawMessage) string
	Run(ctx context.Context, args json.RawMessage) Result
}

type Workspace struct {
	Cwd   string
	Spill string

	shellCache *shellCache
}

func Core(ws Workspace) []Tool {
	if ws.shellCache == nil {
		ws.shellCache = &shellCache{}
	}
	return []Tool{
		read{ws}, write{ws}, edit{ws}, bash{ws}, grep{ws}, glob{ws}, list{ws},
	}
}

func Failure(format string, args ...any) Result {
	return Result{Text: fmt.Sprintf(format, args...), IsError: true}
}

func text(key string) string { return instructions.Text(key) }

func render(key string, data any) string { return instructions.Render(key, data) }

func renderFailure(key string, data any) Result {
	return Result{Text: instructions.Render(key, data), IsError: true}
}

func spec[T any](name string) llm.ToolSpec {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("tools: schema for %s: %v", name, err))
	}
	for prop, field := range schema.Properties {
		field.Description = instructions.Text("tool." + name + ".arg." + prop)
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Sprintf("tools: encode schema for %s: %v", name, err))
	}
	return llm.ToolSpec{Name: name, Description: instructions.Text("tool." + name + ".description"), Parameters: encoded}
}

func decode[T any](raw json.RawMessage) (T, error) {
	var args T
	if len(raw) == 0 {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, fmt.Errorf("invalid arguments: %w", err)
	}
	return args, nil
}

func label[T any](raw json.RawMessage, pick func(T) string) string {
	args, err := decode[T](raw)
	if err != nil {
		return ""
	}
	return pick(args)
}
