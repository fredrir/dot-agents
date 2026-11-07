package app

// Phase B3: chronological timeline dialog and the richer timeline entries
// recorded from agent and team events.
//
// The shell already records turn boundaries, tool activity, sends, sessions and
// mode changes. This file adds the events the team feed does not cover:
// delegations, messages between agents, permission decisions and plan-mode
// blocks. Everything lands in the bounded Model.timeline slice and is rendered
// by agentsview.Timeline.

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/agentsview"
)

// TimelineRows converts app timeline entries into the agentsview data model.
// An entry without an agent belongs to the lead.
func TimelineRows(entries []TimelineEntry) []agentsview.Entry {
	rows := make([]agentsview.Entry, 0, len(entries))
	for _, entry := range entries {
		agentName := b3FirstNonEmpty(entry.Agent, domainRoot)
		rows = append(rows, agentsview.Entry{
			At: entry.At, Kind: entry.Kind, Agent: agentName,
			Text: entry.Text, Status: entry.Status,
		})
	}
	return rows
}

func (m *Model) timelineAgentNames() []string {
	names := []string{domainRoot}
	for _, view := range m.agents.list() {
		if view.Name == "" || view.Name == domainRoot {
			continue
		}
		names = append(names, view.Name)
	}
	return names
}

func (m *Model) openTimeline() tea.Cmd {
	timeline := agentsview.NewTimeline()
	timeline.SetEntries(TimelineRows(m.Timeline()))
	timeline.SetAgents(m.timelineAgentNames())
	return m.pushModal(timeline)
}

// b3TimelineEvent records the events that are not already covered by the
// shell's built-in timeline entries. It has no asynchronous work to return.
func b3TimelineEvent(m *Model, event agent.Event) {
	switch event.Kind {
	case agent.EventApprovalRequested:
		if event.Approval == nil {
			return
		}
		m.recordTimeline("permission", domainRoot,
			b3OneLine(event.Approval.Tool+" "+event.Approval.Label), "pending")
	case agent.EventApprovalResolved:
		if event.Approval == nil {
			return
		}
		status := event.Decision.String()
		if event.Cancelled {
			status = "cancelled"
		}
		m.recordTimeline("permission", domainRoot,
			b3OneLine(event.Approval.Tool+" "+event.Approval.Label), status)
	case agent.EventMessage:
		b3MessageTimeline(m, event.Message)
	default:
		// Streaming, lifecycle and settlement events are not timeline entries;
		// the shell already records turn boundaries and tool activity.
	}
}

func b3MessageTimeline(m *Model, message llm.Message) {
	switch message.Role {
	case llm.RoleUser:
		switch message.Origin {
		case llm.OriginNotice, llm.OriginUser, llm.OriginMessage:
			sender := b3FirstNonEmpty(message.Sender, domainRoot)
			m.recordTimeline("message", sender, b3Clip(b3OneLine(message.Text()), 160), string(message.Origin))
		default:
			// Typed input is recorded by the shell as "send"; identity and task
			// prompts are represented by the delegation itself.
		}
	case llm.RoleTool:
		for _, part := range message.Parts {
			if part.Kind != llm.PartToolResult {
				continue
			}
			if part.Summary == "plan mode" || strings.HasPrefix(part.Text, "plan mode:") {
				m.recordTimeline("permission", domainRoot,
					part.Name+" blocked: mutations and delegation are blocked in plan mode", "blocked")
			} else if part.Summary == "denied" || strings.HasPrefix(part.Text, "permission denied:") {
				m.recordTimeline("permission", domainRoot, part.Name+" denied by the user", "denied")
			}
		}
	case llm.RoleAssistant:
		if message.Error != "" {
			m.recordTimeline("error", domainRoot, b3Clip(b3OneLine(message.Error), 160), "error")
		}
	}
}

// b3TimelineEmpty is the empty state hint for tests and integration checks.
const b3TimelineEmpty = "activity will appear here"
