package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/fredrir/dot-agents/internal/llm"
)

type Result struct {
	Text    string
	Summary string
	IsError bool
}

type Tool interface {
	Spec() llm.ToolSpec
	// Label is the one-line subject shown next to the tool name, such as a path or command.
	Label(args json.RawMessage) string
	Run(ctx context.Context, args json.RawMessage) Result
}

type Workspace struct {
	Cwd   string
	Spill string

	// shellCache is the resolved POSIX shell shared by every tool built from
	// this Workspace. It is a pointer so copying Workspace by value (Core hands
	// one to each tool) keeps a single resolution.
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

func spec[T any](name, description string) llm.ToolSpec {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("tools: schema for %s: %v", name, err))
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Sprintf("tools: encode schema for %s: %v", name, err))
	}
	return llm.ToolSpec{Name: name, Description: description, Parameters: encoded}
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
