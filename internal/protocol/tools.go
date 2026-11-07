package protocol

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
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

const ResponderOnly = responderOnly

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

func delegation(name, description, promptDescription string, fork bool) Tool {
	return Tool{
		Name:        name,
		Label:       "Subagent",
		Description: description + subagentLifecycleSuffix,
		Parameters: object(
			str("cwd", subagentCwd),
			str("description", subagentLabel).req(),
			str("name", subagentName),
			str("prompt", promptDescription).req(),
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
		delegation(ToolSubagent, subagentFreshDescription, subagentFreshPrompt, false),
		delegation(ToolSubagentFork, subagentForkDescription, subagentForkPrompt, true),
		{
			Name: ToolSendMessage, Label: "Send message", Description: sendMessageText,
			Parameters: object(str("agent", sendMessageAgent).req(), str("message", sendMessageBody).req()),
			Output:     outputObject([]string{"messageId"}, map[string]any{"messageId": map[string]any{"type": "string"}}),
		},
		{
			Name: ToolWaitAgent, Label: "Wait agent", Description: waitAgentText,
			Parameters: object(integer("timeout_ms", waitAgentTimeout)),
			Output:     outputObject([]string{"timedOut"}, map[string]any{"timedOut": map[string]any{"type": "boolean"}}),
		},
		{
			Name: ToolListAgents, Label: "List agents", Description: listAgentsText,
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
			Name: ToolInterruptAgent, Label: "Interrupt agent", Description: interruptAgentText,
			Parameters: object(str("agent", interruptAgentAgent).req()),
			Output:     outputObject([]string{"accepted"}, map[string]any{"accepted": map[string]any{"type": "boolean"}}),
		},
		{
			Name: ToolTaskCreate, Label: "Create task", Description: taskCreateText,
			Parameters: object(
				str("subject", taskSubject).req(),
				str("description", taskDescription).req(),
				stringList("blocked_by", taskBlockedBy),
				stringList("write_scopes", taskWriteScopes),
			),
			Output: mustJSON(taskViewSchema),
		},
		{
			Name: ToolTaskList, Label: "List tasks", Description: taskListText,
			Parameters: object(
				enum("status", taskStatusFilter, "pending", "in_progress", "completed"),
				str("owner", taskOwnerFilter),
				boolean("unowned", taskUnownedFilter),
				boolean("ready", taskReadyFilter),
				integer("cursor", taskCursor),
				integer("limit", taskLimit),
			),
			Output: outputObject([]string{"tasks"}, map[string]any{
				"tasks":      map[string]any{"type": "array", "items": taskViewSchema},
				"nextCursor": map[string]any{"type": "integer"},
			}),
		},
		{
			Name: ToolTaskGet, Label: "Get task", Description: taskGetText,
			Parameters: object(str("task_id", taskID).req()),
			Output:     mustJSON(taskViewSchema),
		},
		{
			Name: ToolTaskUpdate, Label: "Update task", Description: taskUpdateText,
			Parameters: object(
				str("task_id", taskID).req(),
				integer("expected_revision", taskExpected).req(),
				enum("action", taskAction, taskActions...).req(),
				str("subject", taskEditSubject),
				str("description", taskEditDescription),
				stringList("blocked_by", taskSetBlockedBy),
				stringList("write_scopes", taskEditScopes),
				str("owner", taskOwner),
			),
			Output: mustJSON(taskViewSchema),
		},
		{
			Name: ToolAnswerDialog, Label: "Answer dialog", Description: answerDialogText,
			Parameters: object(
				integer("dialog_id", answerDialogID).req(),
				str("value", answerDialogValue),
				boolean("confirmed", answerDialogConfirmed),
				boolean("cancel", answerDialogCancel),
			),
			Output: outputObject([]string{"answered"}, map[string]any{"answered": map[string]any{"type": "boolean"}}),
		},
		{
			Name: ToolPin, Label: "Pin", Description: pinText,
			Parameters: object(str("text", pinBody).req()),
			Output:     outputObject([]string{"id"}, map[string]any{"id": map[string]any{"type": "integer"}}),
		},
		{
			Name: ToolUnpin, Label: "Unpin", Description: unpinText,
			Parameters: object(integer("id", unpinID).req()),
			Output:     outputObject([]string{"removed"}, map[string]any{"removed": map[string]any{"type": "boolean"}}),
		},
	}
}

func delegationToolNames() []string {
	names := []string{ToolSubagent, ToolSubagentFork}
	slices.Sort(names)
	return names
}

// ToolsFor returns the kernel tools an agent at depth may use. An agent that
// has reached maxDepth is a leaf: offering it subagent or subagent_fork would
// only invite a call the kernel rejects with a depth-limit error, so those two
// tools are omitted there.
func ToolsFor(depth, maxDepth int) []Tool {
	all := Tools()
	if depth < maxDepth {
		return all
	}
	return slices.DeleteFunc(all, func(tool Tool) bool {
		return tool.Name == ToolSubagent || tool.Name == ToolSubagentFork
	})
}

// ResponderTools returns the only tool a dialog responder may call. The kernel
// rejects every other tool for a responder, so its toolset is just this one.
func ResponderTools() []Tool {
	return slices.DeleteFunc(Tools(), func(tool Tool) bool { return tool.Name != ToolAnswerDialog })
}

func SystemPrompt() string { return SystemPromptFor(true) }

// SystemPromptFor returns the kernel guidance for an agent that may or may not
// delegate. The delegation guidance is omitted for a leaf agent because it has
// no delegation tools; the shared team policy still applies.
func SystemPromptFor(canDelegate bool) string {
	if !canDelegate {
		return teamPolicy
	}
	quoted := make([]string, 0, 2)
	for _, name := range delegationToolNames() {
		quoted = append(quoted, "`"+name+"`")
	}
	return fmt.Sprintf(delegationGuidanceFormat, strings.Join(quoted, " or ")) + "\n\n" + teamPolicy
}
