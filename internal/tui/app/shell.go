package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tools"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

type shellDoneMsg struct {
	seq    int
	result tools.Result
}

func init() {
	registerMessage(func(m *Model, msg shellDoneMsg) tea.Cmd { return m.onShellDone(msg) })
}

func shellCommand(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "!!") {
		return "", false
	}
	return strings.TrimPrefix(trimmed, "!"), true
}

func (m *Model) LocalShellRunning() bool { return cStateFor(m).shell != nil }

func (m *Model) CancelLocalShell() {
	state := cStateFor(m)
	run := state.shell
	if run == nil || run.cancelled {
		return
	}
	run.cancelled = true
	if run.cancel != nil {
		run.cancel()
	}
}

func (m *Model) submitShell(command string) tea.Cmd {
	if strings.TrimSpace(command) == "" {
		return nil
	}
	state := cStateFor(m)
	if state.shell != nil {
		return m.notify("a shell command is still running", toastWarn)
	}
	m.input.SetValue("")
	m.saveDraft()

	label := b3OneLine(command)
	tool := &transcript.Tool{Name: "bash", Label: label, Running: true, Started: time.Now()}
	m.feed.Append(tool)
	if m.child == nil {
		m.view.Bottom()
	}
	m.recordTimeline("shell", domainRoot, label, "started")

	ctx, cancel := context.WithCancel(m.ctx)
	state.shellSeq++
	seq := state.shellSeq
	state.shell = &cShellRun{seq: seq, cancel: cancel, tool: tool}

	cwd, spill := m.cwd(), ""
	if home := m.layoutPaths().Home; home != "" {
		spill = m.layoutPaths().Spill(m.teamID)
	}
	return tea.Batch(m.animate(), func() tea.Msg {
		raw, _ := json.Marshal(map[string]any{"command": command})
		var runner tools.Tool
		for _, candidate := range tools.Core(tools.Workspace{Cwd: cwd, Spill: spill}) {
			if candidate.Spec().Name == "bash" {
				runner = candidate
				break
			}
		}
		if runner == nil {
			return shellDoneMsg{seq: seq, result: tools.Result{
				Text: "bash tool is unavailable", Summary: "failed", IsError: true,
			}}
		}
		return shellDoneMsg{seq: seq, result: runner.Run(ctx, raw)}
	})
}

func (m *Model) onShellDone(msg shellDoneMsg) tea.Cmd {
	state := cStateFor(m)
	run := state.shell
	if run == nil || run.seq != msg.seq {
		return nil
	}
	state.shell = nil
	summary, output, failed := msg.result.Summary, msg.result.Text, msg.result.IsError
	if run.cancelled {
		summary = "interrupted"
		if !strings.Contains(strings.ToLower(output), "cancel") {
			output = strings.TrimRight(output+"\n\ncancelled", "\n")
		}
	}
	run.tool.Finish(output, summary, failed)
	if !run.cancelled && strings.HasPrefix(output, "start bash:") {
		m.addIssue(IssueError, "shell command could not start: "+output, true, nil)
		return tea.Batch(m.animate(), m.notify("shell command could not start", toastError))
	}
	return m.animate()
}
