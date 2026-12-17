package protocol

import (
	"strings"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/domain"
)

type Pin struct {
	ID   int64
	Text string
}

func RootIdentity() string {
	return instructions.Render("system.root_identity", map[string]any{"Name": domain.RootName}) +
		"\n\n" + instructions.Text("system.messaging_guidance")
}

func ChildIdentity(parentAddress, selfAddress string) string {
	return instructions.Render("system.child_identity", map[string]any{
		"Parent": parentAddress,
		"Self":   selfAddress,
		"Root":   domain.RootName,
	}) + "\n\n" + instructions.Text("system.messaging_guidance")
}

func ChildPrompt(identity, prompt string) []string {
	return []string{identity, prompt, instructions.Text("system.result_delivery_guidance")}
}

func AgentMessage(senderAddress, text string) []string {
	return []string{instructions.Render("message.agent_message", map[string]any{
		"Sender": senderAddress,
		"Text":   text,
	})}
}

func settlementSummary(child string, reason domain.StopReason) string {
	switch reason {
	case domain.StopCompleted:
		return instructions.Render("settlement.completed", map[string]any{"Child": child})
	case domain.StopAborted:
		return instructions.Render("settlement.aborted", map[string]any{"Child": child})
	case domain.StopMaxTokens:
		return instructions.Render("settlement.max_tokens", map[string]any{"Child": child})
	case domain.StopRefusal:
		return instructions.Render("settlement.refusal", map[string]any{"Child": child})
	case domain.StopError:
		return instructions.Render("settlement.error", map[string]any{"Child": child})
	default:
		return instructions.Render("settlement.abnormal", map[string]any{"Child": child, "Reason": reason})
	}
}

func Settlement(child string, reason domain.StopReason, closing string, omitClosing bool, diagnostic string) []string {
	parts := []string{settlementSummary(child, reason)}
	switch {
	case omitClosing:
		parts = append(parts, instructions.Text("settlement.closing_omitted"))
	case closing == "":
		parts = append(parts, instructions.Text("settlement.closing_missing"))
	default:
		parts = append(parts, instructions.Text("settlement.closing_header"), closing)
	}
	if diagnostic != "" {
		parts = append(parts, diagnostic)
	}
	return parts
}

func Restarted(waitInterrupted bool) []string {
	notice := instructions.Text("restart.notice")
	if waitInterrupted {
		return []string{notice + " " + instructions.Text("restart.wait")}
	}
	return []string{notice}
}

func CompactionMarker(identity string, tokensBefore int64, sessionFile string, pins []Pin) string {
	marker := identity + "\n\n" + instructions.Render("compaction.marker", map[string]any{
		"Tokens":  tokensBefore,
		"Session": sessionFile,
	})
	if len(pins) == 0 {
		return marker
	}
	lines := []string{marker, "", instructions.Text("compaction.pinned_header")}
	for _, pin := range pins {
		lines = append(lines, instructions.Render("compaction.pin_line", map[string]any{
			"ID":   pin.ID,
			"Text": pin.Text,
		}))
	}
	return strings.Join(lines, "\n")
}

func RenderStarted(name string) string {
	return instructions.Render("render.started_subagent", map[string]any{"Name": name})
}

func RenderDelivered(agent string) string {
	return instructions.Render("render.message_delivered", map[string]any{"Agent": agent})
}

func RenderInterrupt(agent string) string {
	return instructions.Render("render.interrupt_requested", map[string]any{"Agent": agent})
}

type AgentRow struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

func RenderAgents(rows []AgentRow) string {
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, instructions.Render("render.agent_row", map[string]any{
			"Name":        row.Name,
			"Status":      row.Status,
			"Description": row.Description,
		}))
	}
	return strings.Join(lines, "\n")
}

type Dialog struct {
	ID          int64
	Method      string
	Title       string
	Message     string
	Options     []string
	Placeholder string
	Prefill     string
	TimeoutMS   int64
}

func dialogDetails(d Dialog) string {
	lines := []string{}
	if d.Title != "" {
		lines = append(lines, instructions.Render("dialog.details.title", map[string]any{"Title": d.Title}))
	}
	if d.Message != "" {
		lines = append(lines, instructions.Render("dialog.details.message", map[string]any{"Message": d.Message}))
	}
	if len(d.Options) > 0 {
		lines = append(lines, instructions.Text("dialog.details.options_header"))
		for _, option := range d.Options {
			lines = append(lines, instructions.Render("dialog.details.option", map[string]any{"Option": option}))
		}
	}
	if d.Placeholder != "" {
		lines = append(lines, instructions.Render("dialog.details.placeholder", map[string]any{"Placeholder": d.Placeholder}))
	}
	if d.Prefill != "" {
		lines = append(lines, instructions.Render("dialog.details.prefill", map[string]any{"Prefill": d.Prefill}))
	}
	if d.TimeoutMS > 0 {
		lines = append(lines, instructions.Render("dialog.details.timeout", map[string]any{
			"Seconds": (d.TimeoutMS + 999) / 1000,
		}))
	}
	return strings.Join(lines, "\n")
}

func ResponderPrompt(d Dialog, parentAddress string) string {
	return instructions.Render("dialog.responder", map[string]any{
		"Method": d.Method,
		"ID":     d.ID,
		"Parent": parentAddress,
	}) + "\n\n" + dialogDetails(d)
}

func EscalatedDialog(childAddress string, d Dialog) []string {
	return []string{instructions.Render("dialog.escalated", map[string]any{
		"Child":  childAddress,
		"Method": d.Method,
		"ID":     d.ID,
	}) + "\n\n" + dialogDetails(d)}
}

func RenderAnswered(id int64) string {
	return instructions.Render("dialog.answered", map[string]any{"ID": id})
}

func TaskBody(task string) string {
	body := strings.TrimSuffix(strings.TrimSpace(task), instructions.Text("system.result_delivery_guidance"))
	if _, rest, ok := strings.Cut(body, instructions.Text("system.messaging_guidance")); ok {
		body = rest
	}
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for len(lines) > 0 && strings.HasPrefix(lines[0], "Delegation depth for") {
		lines = lines[1:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
