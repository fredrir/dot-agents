package protocol

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/fredrir/dot-agents/instructions"
)

const (
	ToolSubagent       = "subagent"
	ToolSubagentFork   = "subagent_fork"
	ToolSendMessage    = "send_message"
	ToolWaitAgent      = "wait_agent"
	ToolListAgents     = "list_agents"
	ToolInterruptAgent = "interrupt_agent"
	ToolTaskCreate     = "team_task_create"
	ToolTaskList       = "team_task_list"
	ToolTaskGet        = "team_task_get"
	ToolTaskUpdate     = "team_task_update"
	ToolPin            = "pin"
	ToolUnpin          = "unpin"
	ToolAnswerDialog   = "answer_dialog"
)

type Tool struct {
	Name         string
	Label        string
	Description  string
	Parameters   json.RawMessage
	Output       json.RawMessage
	ForkSnapshot bool
}

type property struct {
	name     string
	schema   map[string]any
	required bool
}

func str(name, description string) property {
	return property{name: name, schema: map[string]any{"type": "string", "description": description}}
}

func integer(name, description string) property {
	return property{name: name, schema: map[string]any{"type": "integer", "description": description}}
}

func boolean(name, description string) property {
	return property{name: name, schema: map[string]any{"type": "boolean", "description": description}}
}

func stringList(name, description string) property {
	return property{name: name, schema: map[string]any{
		"type": "array", "items": map[string]any{"type": "string"}, "description": description,
	}}
}

func enum(name, description string, values ...string) property {
	return property{name: name, schema: map[string]any{"type": "string", "enum": values, "description": description}}
}

func (p property) req() property {
	p.required = true
	return p
}

func object(properties ...property) json.RawMessage {
	props := map[string]any{}
	required := []string{}
	for _, p := range properties {
		props[p.name] = p.schema
		if p.required {
			required = append(required, p.name)
		}
	}
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return mustJSON(schema)
}

func mustJSON(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("protocol: encode schema: %v", err))
	}
	return encoded
}

var taskViewSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"id", "revision", "subject", "description", "status", "blockedBy", "writeScopes", "ready", "writeScopeWarnings"},
	"properties": map[string]any{
		"id":                 map[string]any{"type": "string"},
		"revision":           map[string]any{"type": "integer"},
		"subject":            map[string]any{"type": "string"},
		"description":        map[string]any{"type": "string"},
		"status":             map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed", "deleted"}},
		"owner":              map[string]any{"type": "string"},
		"blockedBy":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"writeScopes":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"ready":              map[string]any{"type": "boolean"},
		"writeScopeWarnings": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	},
}

func outputObject(required []string, properties map[string]any) json.RawMessage {
	return mustJSON(map[string]any{
		"type": "object", "additionalProperties": false, "required": required, "properties": properties,
	})
}

func delegation(name string, fork bool) Tool {
	return Tool{
		Name:        name,
		Label:       instructions.Text("tool." + name + ".label"),
		Description: instructions.Text("tool." + name + ".description"),
		Parameters: object(
			str("cwd", instructions.Text("tool.subagent.arg.cwd")),
			str("description", instructions.Text("tool.subagent.arg.description")).req(),
			str("name", instructions.Text("tool.subagent.arg.name")),
			str("prompt", instructions.Text("tool."+name+".arg.prompt")).req(),
		),
		Output: outputObject([]string{"kind", "name"}, map[string]any{
			"kind": map[string]any{"type": "string", "const": "activation"},
			"name": map[string]any{"type": "string"},
		}),
		ForkSnapshot: fork,
	}
}

func Tools() []Tool {
	taskActions := []string{"claim", "release", "edit", "set_dependencies", "complete", "reopen", "reassign", "delete"}
	return []Tool{
		delegation(ToolSubagent, false),
		delegation(ToolSubagentFork, true),
		{
			Name: ToolSendMessage, Label: instructions.Text("tool.send_message.label"), Description: instructions.Text("tool.send_message.description"),
			Parameters: object(
				str("agent", instructions.Text("tool.send_message.arg.agent")).req(),
				str("message", instructions.Text("tool.send_message.arg.message")).req(),
			),
			Output: outputObject([]string{"messageId"}, map[string]any{"messageId": map[string]any{"type": "string"}}),
		},
		{
			Name: ToolWaitAgent, Label: instructions.Text("tool.wait_agent.label"), Description: instructions.Text("tool.wait_agent.description"),
			Parameters: object(integer("timeout_ms", instructions.Text("tool.wait_agent.arg.timeout_ms"))),
			Output:     outputObject([]string{"timedOut"}, map[string]any{"timedOut": map[string]any{"type": "boolean"}}),
		},
		{
			Name: ToolListAgents, Label: instructions.Text("tool.list_agents.label"), Description: instructions.Text("tool.list_agents.description"),
			Parameters: object(),
			Output: mustJSON(map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"name", "status"},
				"properties": map[string]any{
					"name":        map[string]any{"type": "string"},
					"status":      map[string]any{"type": "string", "enum": []string{"running", "inactive", "corrupt", "unsupported", "unavailable"}},
					"description": map[string]any{"type": "string"},
				},
			}}),
		},
		{
			Name: ToolInterruptAgent, Label: instructions.Text("tool.interrupt_agent.label"), Description: instructions.Text("tool.interrupt_agent.description"),
			Parameters: object(str("agent", instructions.Text("tool.interrupt_agent.arg.agent")).req()),
			Output:     outputObject([]string{"accepted"}, map[string]any{"accepted": map[string]any{"type": "boolean"}}),
		},
		{
			Name: ToolTaskCreate, Label: instructions.Text("tool.team_task_create.label"), Description: instructions.Text("tool.team_task_create.description"),
			Parameters: object(
				str("subject", instructions.Text("tool.team_task_create.arg.subject")).req(),
				str("description", instructions.Text("tool.team_task_create.arg.description")).req(),
				stringList("blocked_by", instructions.Text("tool.team_task_create.arg.blocked_by")),
				stringList("write_scopes", instructions.Text("tool.team_task_create.arg.write_scopes")),
			),
			Output: mustJSON(taskViewSchema),
		},
		{
			Name: ToolTaskList, Label: instructions.Text("tool.team_task_list.label"), Description: instructions.Text("tool.team_task_list.description"),
			Parameters: object(
				enum("status", instructions.Text("tool.team_task_list.arg.status"), "pending", "in_progress", "completed"),
				str("owner", instructions.Text("tool.team_task_list.arg.owner")),
				boolean("unowned", instructions.Text("tool.team_task_list.arg.unowned")),
				boolean("ready", instructions.Text("tool.team_task_list.arg.ready")),
				integer("cursor", instructions.Text("tool.team_task_list.arg.cursor")),
				integer("limit", instructions.Text("tool.team_task_list.arg.limit")),
			),
			Output: outputObject([]string{"tasks"}, map[string]any{
				"tasks":      map[string]any{"type": "array", "items": taskViewSchema},
				"nextCursor": map[string]any{"type": "integer"},
			}),
		},
		{
			Name: ToolTaskGet, Label: instructions.Text("tool.team_task_get.label"), Description: instructions.Text("tool.team_task_get.description"),
			Parameters: object(str("task_id", instructions.Text("tool.team_task_get.arg.task_id")).req()),
			Output:     mustJSON(taskViewSchema),
		},
		{
			Name: ToolTaskUpdate, Label: instructions.Text("tool.team_task_update.label"), Description: instructions.Text("tool.team_task_update.description"),
			Parameters: object(
				str("task_id", instructions.Text("tool.team_task_update.arg.task_id")).req(),
				integer("expected_revision", instructions.Text("tool.team_task_update.arg.expected_revision")).req(),
				enum("action", instructions.Text("tool.team_task_update.arg.action"), taskActions...).req(),
				str("subject", instructions.Text("tool.team_task_update.arg.subject")),
				str("description", instructions.Text("tool.team_task_update.arg.description")),
				stringList("blocked_by", instructions.Text("tool.team_task_update.arg.blocked_by")),
				stringList("write_scopes", instructions.Text("tool.team_task_update.arg.write_scopes")),
				str("owner", instructions.Text("tool.team_task_update.arg.owner")),
			),
			Output: mustJSON(taskViewSchema),
		},
		{
			Name: ToolAnswerDialog, Label: instructions.Text("tool.answer_dialog.label"), Description: instructions.Text("tool.answer_dialog.description"),
			Parameters: object(
				integer("dialog_id", instructions.Text("tool.answer_dialog.arg.dialog_id")).req(),
				str("value", instructions.Text("tool.answer_dialog.arg.value")),
				boolean("confirmed", instructions.Text("tool.answer_dialog.arg.confirmed")),
				boolean("cancel", instructions.Text("tool.answer_dialog.arg.cancel")),
			),
			Output: outputObject([]string{"answered"}, map[string]any{"answered": map[string]any{"type": "boolean"}}),
		},
		{
			Name: ToolPin, Label: instructions.Text("tool.pin.label"), Description: instructions.Text("tool.pin.description"),
			Parameters: object(str("text", instructions.Text("tool.pin.arg.text")).req()),
			Output:     outputObject([]string{"id"}, map[string]any{"id": map[string]any{"type": "integer"}}),
		},
		{
			Name: ToolUnpin, Label: instructions.Text("tool.unpin.label"), Description: instructions.Text("tool.unpin.description"),
			Parameters: object(integer("id", instructions.Text("tool.unpin.arg.id")).req()),
			Output:     outputObject([]string{"removed"}, map[string]any{"removed": map[string]any{"type": "boolean"}}),
		},
	}
}

func delegationToolNames() []string {
	names := []string{ToolSubagent, ToolSubagentFork}
	slices.Sort(names)
	return names
}

func ToolsFor(depth, maxDepth int) []Tool {
	all := Tools()
	if depth < maxDepth {
		return all
	}
	return slices.DeleteFunc(all, func(tool Tool) bool {
		return tool.Name == ToolSubagent || tool.Name == ToolSubagentFork
	})
}

func ResponderTools() []Tool {
	return slices.DeleteFunc(Tools(), func(tool Tool) bool { return tool.Name != ToolAnswerDialog })
}

func SystemPrompt() string { return SystemPromptFor(true) }

func SystemPromptFor(canDelegate bool) string {
	policy := instructions.Text("system.team_policy")
	if !canDelegate {
		return policy
	}
	quoted := make([]string, 0, 2)
	for _, name := range delegationToolNames() {
		quoted = append(quoted, "`"+name+"`")
	}
	guidance := instructions.Render("system.delegation_guidance", map[string]any{
		"Tools": strings.Join(quoted, " or "),
	})
	return guidance + "\n\n" + policy
}
