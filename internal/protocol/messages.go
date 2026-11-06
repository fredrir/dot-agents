package protocol

import (
	"fmt"
	"strings"

	"github.com/fredrir/dot-agents/internal/domain"
)

type Pin struct {
	ID   int64
	Text string
}

func RootIdentity() string {
	return fmt.Sprintf(rootIdentityFormat, domain.RootName) + "\n\n" + messagingGuidance
}

func ChildIdentity(parentAddress, selfAddress string, depth, maxDepth int) string {
	identity := fmt.Sprintf(childIdentityFormat, parentAddress, selfAddress, domain.RootName) + "\n\n" + messagingGuidance
	if depth < maxDepth {
		return identity
	}
	limits := make([]string, 0, 2)
	for _, name := range delegationToolNames() {
		limits = append(limits, fmt.Sprintf(depthLimitFormat, name, depth, maxDepth, name))
	}
	return identity + "\n\n" + strings.Join(limits, "\n")
}

func ChildPrompt(identity, prompt string) []string {
	return []string{identity, prompt, resultDeliveryGuidance}
}

func AgentMessage(senderAddress, text string) []string {
	return []string{fmt.Sprintf(agentMessagePrefixFormat, senderAddress) + text}
}

func settlementSummary(child string, reason domain.StopReason) string {
	subject := "Background subagent " + child
	switch reason {
	case domain.StopCompleted:
		return subject + " finished and will do no further work unless you send it more."
	case domain.StopAborted:
		return subject + " was stopped before it finished."
	case domain.StopMaxTokens:
		return subject + " ran out of room before it finished."
	case domain.StopRefusal:
		return subject + " declined the task."
	case domain.StopError:
		return subject + " failed before it finished."
	default:
		return fmt.Sprintf("%s ended abnormally (%s) before it finished.", subject, reason)
	}
}

func Settlement(child string, reason domain.StopReason, closing string, omitClosing bool, diagnostic string) []string {
	parts := []string{settlementSummary(child, reason)}
	switch {
	case omitClosing:
		parts = append(parts, closingOmitted)
	case closing == "":
		parts = append(parts, closingMissing)
	default:
		parts = append(parts, closingHeader, closing)
	}
	if diagnostic != "" {
		parts = append(parts, diagnostic)
	}
	return parts
}

func Restarted(waitInterrupted bool) []string {
	if waitInterrupted {
		return []string{restartedNotice + " " + restartedWait}
	}
	return []string{restartedNotice}
}

func CompactionMarker(identity string, tokensBefore int64, sessionFile string, pins []Pin) string {
	marker := identity + "\n\n" + fmt.Sprintf(compactionFormat, tokensBefore, sessionFile)
	if len(pins) == 0 {
		return marker
	}
	lines := []string{marker, "", pinnedHeader}
	for _, pin := range pins {
		lines = append(lines, fmt.Sprintf("[pin %d] %s", pin.ID, pin.Text))
	}
	return strings.Join(lines, "\n")
}

func RenderStarted(name string) string { return "started subagent " + name }

func RenderDelivered(agent string) string { return "message delivered to agent " + agent }

func RenderInterrupt(agent string) string { return "interrupt requested for agent " + agent }

type AgentRow struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

func RenderAgents(rows []AgentRow) string {
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		line := fmt.Sprintf("%s [%s]", row.Name, row.Status)
		if row.Description != "" {
			line += " — " + row.Description
		}
		lines = append(lines, line)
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
		lines = append(lines, "Title: "+d.Title)
	}
	if d.Message != "" {
		lines = append(lines, "Message: "+d.Message)
	}
	if len(d.Options) > 0 {
		lines = append(lines, "Options:")
		for _, option := range d.Options {
			lines = append(lines, "- "+option)
		}
	}
	if d.Placeholder != "" {
		lines = append(lines, "Placeholder: "+d.Placeholder)
	}
	if d.Prefill != "" {
		lines = append(lines, "Prefilled text:", d.Prefill)
	}
	if d.TimeoutMS > 0 {
		lines = append(lines, fmt.Sprintf("Expires in %d seconds.", (d.TimeoutMS+999)/1000))
	}
	return strings.Join(lines, "\n")
}

func ResponderPrompt(d Dialog, parentAddress string) string {
	return fmt.Sprintf(responderFormat, d.Method, d.ID, parentAddress) + "\n\n" + dialogDetails(d)
}

func EscalatedDialog(childAddress string, d Dialog) []string {
	return []string{fmt.Sprintf(escalatedFormat, childAddress, d.Method, childAddress, d.ID) + "\n\n" + dialogDetails(d)}
}

func RenderAnswered(id int64) string { return fmt.Sprintf("answered dialog %d", id) }

// TaskBody recovers the delegated prompt from a task that ChildPrompt wrapped in identity and delivery guidance.
func TaskBody(task string) string {
	body := strings.TrimSuffix(strings.TrimSpace(task), resultDeliveryGuidance)
	if _, rest, ok := strings.Cut(body, messagingGuidance); ok {
		body = rest
	}
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for len(lines) > 0 && strings.HasPrefix(lines[0], "Delegation depth for") {
		lines = lines[1:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
