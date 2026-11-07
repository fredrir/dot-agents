package app

// Phase B3: rewind dialog.
//
// Rewind targets come from the agent's file checkpoints plus safe conversation
// boundaries from Agent.ConversationTargets. Two modes are offered:
//
//   - conversation only calls Agent.RewindConversation, which truncates the
//     in-memory and persisted transcript and leaves the workspace alone.
//   - code + conversation calls Session.Rewind (Agent.RewindContext), which
//     restores every snapshotted file changed after the checkpoint and
//     truncates the transcript to the checkpoint boundary.
//
// A failed rewind keeps the current screen and posts a persistent, retryable
// issue.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/session"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// RewindMode selects whether the workspace is restored too.
type RewindMode string

const (
	// RewindConversationOnly truncates the transcript and keeps current files.
	RewindConversationOnly RewindMode = "conversation"
	// RewindCodeAndConversation restores files and truncates the transcript.
	RewindCodeAndConversation RewindMode = "code"
)

// RewindTarget is one selectable row in the rewind dialog. Index is the
// checkpoint passed to Session.Rewind (-1 means before all of them); Keep is
// the message count passed to Agent.RewindConversation.
type RewindTarget struct {
	Index        int
	Keep         int
	Kind         string
	At           time.Time
	Tool         string
	Path         string
	Detail       string
	Message      int
	Preview      string
	Unreversible bool
	Disabled     bool
	Reason       string
}

// RewindApplyFunc starts a rewind and returns the command that reports its
// result. Tests inject a fake to exercise the dialog without an agent.
type RewindApplyFunc func(target RewindTarget, mode RewindMode) tea.Cmd

const (
	rewindKindCheckpoint = "checkpoint"
	rewindKindMessage    = "message"
	rewindKindBeforeAll  = "before"
	rewindPickLimit      = 12
)

// RewindTargets builds the picker rows. Checkpoints are newest first so the
// most likely undo is at the top; recent safe conversation boundaries follow.
// boundaries are the indexes from Agent.ConversationTargets (each value is the
// message count kept when rewinding to that user turn, the final one is the end
// of the conversation).
func RewindTargets(checkpoints []agent.Checkpoint, messages []llm.Message, boundaries []int) []RewindTarget {
	targets := make([]RewindTarget, 0, len(checkpoints)+len(boundaries)+1)
	for i := len(checkpoints) - 1; i >= 0; i-- {
		checkpoint := checkpoints[i]
		index := checkpoint.Index
		if index < 0 || index >= len(checkpoints) {
			index = i
		}
		target := RewindTarget{
			Index: index, Keep: checkpoint.MessageIndex, Kind: rewindKindCheckpoint,
			At: checkpoint.At, Tool: checkpoint.Tool, Path: checkpoint.Path,
			Detail: checkpoint.Detail, Message: checkpoint.MessageIndex,
			Unreversible: checkpoint.Unreversible,
		}
		target.Preview = b3CheckpointPreview(target)
		targets = append(targets, target)
	}
	if len(checkpoints) > 0 {
		targets = append(targets, RewindTarget{
			Index: -1, Keep: 0, Kind: rewindKindBeforeAll,
			Preview: "before every recorded action",
		})
	}

	// Newest conversation boundary first, skipping duplicates and the end of
	// the conversation (which changes nothing).
	added := 0
	seen := map[int]bool{}
	for i := len(boundaries) - 1; i >= 0 && added < rewindPickLimit; i-- {
		keep := boundaries[i]
		if keep < 0 || keep > len(messages) || seen[keep] {
			continue
		}
		seen[keep] = true
		if keep >= len(messages) {
			// The end of the conversation is a no-op boundary; omit it so the
			// newest real rewind target is selected by default.
			continue
		}
		target := RewindTarget{Kind: rewindKindMessage, Keep: keep, Message: keep}
		message := messages[keep]
		target.Preview = b3Clip(b3OneLine(message.Text()), 200)
		if message.Time > 0 {
			target.At = time.UnixMilli(message.Time)
		}
		target.Index = b3CheckpointAt(checkpoints, keep)
		if target.Index >= len(checkpoints)-1 && len(checkpoints) > 0 {
			// No checkpoint after this turn: code + conversation only needs to
			// truncate the transcript.
			target.Index = len(checkpoints) - 1
		}
		if len(checkpoints) == 0 {
			target.Index = -1
		}
		targets = append(targets, target)
		added++
	}
	return targets
}

// b3CheckpointAt maps a conversation boundary to the checkpoint that keeps the
// matching messages. It returns -1 when the first checkpoint is already after
// the boundary.
func b3CheckpointAt(checkpoints []agent.Checkpoint, keep int) int {
	for i, checkpoint := range checkpoints {
		if checkpoint.MessageIndex > keep {
			return i - 1
		}
	}
	if len(checkpoints) == 0 {
		return -1
	}
	return len(checkpoints) - 1
}

func b3CheckpointPreview(target RewindTarget) string {
	parts := []string{b3OneLine(target.Tool)}
	if path := b3OneLine(target.Path); path != "" {
		parts = append(parts, path)
	} else if target.Detail != "" {
		parts = append(parts, b3Clip(b3OneLine(target.Detail), 120))
	}
	if target.Unreversible {
		parts = append(parts, "irreversible")
	}
	return strings.Join(parts, " ")
}

// OpenRewind shows the picker with an injected apply function. It is the test
// seam; the alt+w action uses openRewindPicker.
func (m *Model) OpenRewind(targets []RewindTarget, apply RewindApplyFunc) tea.Cmd {
	return m.pushModal(&rewindModal{targets: targets, apply: apply})
}

func (m *Model) openRewindPicker() tea.Cmd {
	if m.session == nil || m.session.Agent == nil {
		return m.notify("no session to rewind", toastWarn)
	}
	if m.session.Agent.Status().Running {
		m.addIssue(IssueWarn, "rewind unavailable while the agent is running",
			"abort the current turn first, then open rewind again", true, nil)
		return m.animate()
	}
	live := m.session.Agent
	targets := RewindTargets(live.Checkpoints(), live.Messages(), live.ConversationTargets())
	return m.OpenRewind(targets, func(target RewindTarget, mode RewindMode) tea.Cmd {
		return m.rewindCommand(target, mode)
	})
}

type rewindModal struct {
	targets    []RewindTarget
	selected   int
	apply      RewindApplyFunc
	scroll     int
	listHeight int
	confirm    bool
	mode       RewindMode
}

var _ overlay.Modal = (*rewindModal)(nil)

func (r *rewindModal) Kind() overlay.Kind { return overlay.Center }
func (r *rewindModal) Title() string      { return "Rewind" }

func (r *rewindModal) Handle(msg tea.Msg) (overlay.Event, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "j", "down":
			if !r.confirm {
				r.move(1)
			}
			return overlay.Event{}, nil, true
		case "k", "up":
			if !r.confirm {
				r.move(-1)
			}
			return overlay.Event{}, nil, true
		case "pgdown":
			if !r.confirm {
				r.move(5)
			}
			return overlay.Event{}, nil, true
		case "pgup":
			if !r.confirm {
				r.move(-5)
			}
			return overlay.Event{}, nil, true
		case "home", "g":
			if !r.confirm {
				r.selected = 0
			}
			return overlay.Event{}, nil, true
		case "end", "G":
			if !r.confirm {
				r.selected = max(len(r.targets)-1, 0)
			}
			return overlay.Event{}, nil, true
		case "c":
			if r.confirm {
				return r.run(RewindConversationOnly)
			}
			return r.beginConfirm(RewindConversationOnly)
		case "C", "shift+c":
			if r.confirm {
				return r.run(RewindCodeAndConversation)
			}
			return r.beginConfirm(RewindCodeAndConversation)
		case "enter":
			if r.confirm {
				// Enter only opens the confirmation; applying is y/C.
				r.confirm = false
				return overlay.Event{}, nil, true
			}
			return r.beginConfirm(RewindCodeAndConversation)
		case "y", "Y":
			if r.confirm {
				return r.run(r.mode)
			}
			return overlay.Event{}, nil, true
		case "n", "N":
			if r.confirm {
				r.confirm = false
			}
			return overlay.Event{}, nil, true
		case "esc":
			if r.confirm {
				// Back to the list. Closing the whole picker is a second esc.
				r.confirm = false
				return overlay.Event{}, nil, true
			}
			return overlay.Close(), nil, true
		}
		return overlay.Event{}, nil, true
	case tea.PasteMsg:
		return overlay.Event{}, nil, true
	case tea.MouseWheelMsg:
		if !r.confirm {
			switch msg.Button {
			case tea.MouseWheelUp:
				r.move(-1)
			case tea.MouseWheelDown:
				r.move(1)
			default:
			}
		}
		return overlay.Event{}, nil, true
	case tea.MouseClickMsg:
		if !r.confirm && msg.Button == tea.MouseLeft {
			r.click(msg.Y)
		}
		return overlay.Event{}, nil, true
	}
	return overlay.Event{}, nil, false
}

// beginConfirm opens the second step. Nothing is applied until the confirm
// page, so Enter on the list can never destroy files by accident.
func (r *rewindModal) beginConfirm(mode RewindMode) (overlay.Event, tea.Cmd, bool) {
	if len(r.targets) == 0 || r.apply == nil {
		return overlay.Event{}, nil, true
	}
	if r.targets[r.selected].Disabled {
		return overlay.Event{}, nil, true
	}
	r.mode = mode
	r.confirm = true
	return overlay.Event{}, nil, true
}

// StatusLine is the one-line fallback when the confirm page cannot draw.
func (r *rewindModal) StatusLine(width int) string {
	if r.confirm {
		return "confirm rewind, y confirm, esc cancel"
	}
	return "rewind: enter choose, esc cancel"
}

// Scroll moves the selected row; the shell forwards wheel and pgup/pgdn here
// when the dialog declines them.
func (r *rewindModal) Scroll(delta int) {
	if !r.confirm {
		r.move(delta)
	}
}

// click selects the list row under the translated content Y coordinate.
func (r *rewindModal) click(y int) {
	row := y - 1 // the first content line is the header
	if row < 0 || row >= r.listHeight {
		return
	}
	index := r.scroll + row
	if index >= 0 && index < len(r.targets) {
		r.selected = index
	}
}

func (r *rewindModal) move(delta int) {
	if len(r.targets) == 0 {
		return
	}
	next := r.selected + delta
	r.selected = min(max(next, 0), len(r.targets)-1)
}

func (r *rewindModal) run(mode RewindMode) (overlay.Event, tea.Cmd, bool) {
	if len(r.targets) == 0 || r.apply == nil {
		return overlay.Event{}, nil, true
	}
	target := r.targets[r.selected]
	if target.Disabled {
		return overlay.Event{}, nil, true
	}
	return overlay.Close(), r.apply(target, mode), true
}

func (r *rewindModal) Render(env overlay.Env) []string {
	width, height := env.Width, env.Height
	if width <= 0 || height <= 0 {
		return nil
	}
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	if r.confirm {
		r.listHeight = 0
		return r.renderConfirm(env, t)
	}
	if len(r.targets) == 0 {
		r.listHeight = 0
		lines := []string{
			b3Fit(t.Text.Bold(true).Render("Nothing to rewind"), width),
			"",
			b3Fit(t.Faint.Render("No checkpoints or user messages have been recorded yet."), width),
			b3Fit(t.Faint.Render("Checkpoints appear after the agent edits, writes or runs bash."), width),
		}
		if height > len(lines)+2 {
			top := max((height-len(lines))/3, 0)
			lines = append(make([]string, top), lines...)
		}
		if len(lines) > height {
			lines = lines[:height]
		}
		return lines
	}

	header := fmt.Sprintf("%d %s, enter to choose a target", len(r.targets), b3Plural(len(r.targets), "target"))
	checkpoints := false
	for _, target := range r.targets {
		if target.Kind == rewindKindCheckpoint || target.Kind == rewindKindBeforeAll {
			checkpoints = true
			break
		}
	}
	if !checkpoints {
		header = "no file checkpoints yet, conversation-only rewind keeps the workspace"
	}
	lines := []string{b3Fit(t.Faint.Render(header), width)}

	reserved := 5
	listHeight := max(height-reserved, 1)
	r.listHeight = listHeight
	if r.selected < r.scroll {
		r.scroll = r.selected
	}
	if r.selected >= r.scroll+listHeight {
		r.scroll = r.selected - listHeight + 1
	}
	end := min(r.scroll+listHeight, len(r.targets))
	for i := r.scroll; i < end; i++ {
		lines = append(lines, b3RewindRow(t, r.targets[i], i == r.selected, width))
	}
	if end < len(r.targets) {
		lines = append(lines, b3Fit(t.Faint.Render(fmt.Sprintf("… %d more", len(r.targets)-end)), width))
	}
	if len(lines) < height {
		lines = append(lines, "")
	}
	target := r.targets[r.selected]
	for _, line := range b3RewindDetail(t, target, width, max(height-len(lines), 1)) {
		if len(lines) >= height {
			break
		}
		lines = append(lines, line)
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

// renderConfirm is the second step. It states exactly what changes, names the
// irreversible part, and defaults to cancel: only y (or a deliberate c/C) on
// this page applies the rewind.
func (r *rewindModal) renderConfirm(env overlay.Env, t *theme.Theme) []string {
	width, height := env.Width, env.Height
	target := r.targets[r.selected]
	lines := make([]string, 0, height)
	title := "code + conversation"
	if r.mode == RewindConversationOnly {
		title = "conversation only"
	}
	lines = append(lines, b3Fit(t.Warning.Bold(true).Render("Confirm rewind: "+title), width))
	files := "files restored"
	if r.mode == RewindConversationOnly {
		files = "files kept"
	}
	lines = append(lines, b3Fit(t.Text.Render("Irreversible: "+files+", messages removed"), width))

	var detail string
	switch target.Kind {
	case rewindKindBeforeAll:
		detail = "from before every recorded action"
	case rewindKindMessage:
		detail = fmt.Sprintf("conversation rewinds to message %d", target.Keep)
	default:
		if r.mode == RewindConversationOnly {
			detail = "the workspace stays as it is now"
		} else {
			detail = fmt.Sprintf("files go back to checkpoint %d", target.Index)
			if path := b3FirstNonEmpty(b3OneLine(target.Path), b3Clip(b3OneLine(target.Detail), 60)); path != "" {
				detail += ": " + path
			}
		}
	}
	if detail != "" && len(lines) < height {
		for _, line := range b3Wrap(detail, width) {
			if len(lines) >= height {
				break
			}
			lines = append(lines, b3Fit(t.Muted.Render(line), width))
		}
	}
	if target.Unreversible && len(lines) < height {
		lines = append(lines, b3Fit(t.Warning.Render("bash changes in this target cannot be undone"), width))
	}
	if len(lines) < height {
		lines = append(lines, b3Fit(t.Faint.Render("Default: cancel. y confirms; c confirms conversation-only."), width))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func b3RewindRow(t *theme.Theme, target RewindTarget, selected bool, width int) string {
	base := t.Text
	if selected {
		base = t.Selected
	}
	marker := "  "
	if selected {
		marker = t.Accent.Inherit(base).Bold(true).Render("▸ ")
	}
	when := "--:--:--"
	if !target.At.IsZero() {
		when = target.At.Format("15:04:05")
	}
	var label string
	switch target.Kind {
	case rewindKindBeforeAll:
		label = "before all actions"
	case rewindKindMessage:
		label = "message, " + b3OneLine(target.Preview)
	default:
		path := b3FirstNonEmpty(b3OneLine(target.Path), b3Clip(b3OneLine(target.Detail), 40))
		label = fmt.Sprintf("%d %s", target.Index, b3OneLine(target.Tool))
		if path != "" {
			label += "  " + path
		}
		if target.Unreversible {
			label += "  irreversible"
		}
	}
	style := base
	if target.Disabled {
		style = t.Faint.Inherit(base)
	}
	if target.Unreversible && !target.Disabled {
		style = t.Warning.Inherit(base)
	}
	text := marker + t.Faint.Inherit(base).Render(when) + base.Render("  ") + style.Render(label)
	return b3Fit(text, width)
}

func b3RewindDetail(t *theme.Theme, target RewindTarget, width, budget int) []string {
	if budget <= 0 {
		return nil
	}
	lines := make([]string, 0, budget)
	if target.Reason != "" {
		lines = append(lines, b3Fit(t.Warning.Render(b3OneLine(target.Reason)), width))
	}
	description := b3OneLine(target.Preview)
	if target.Kind == rewindKindCheckpoint {
		description = b3CheckpointPreview(target)
		if target.Detail != "" && target.Tool == "bash" {
			description += ", " + b3Clip(b3OneLine(target.Detail), 160)
		}
	}
	for _, line := range b3Wrap(description, width) {
		if len(lines) >= budget {
			break
		}
		lines = append(lines, b3Fit(t.Muted.Render(line), width))
	}
	if len(lines) < budget {
		hint := "c keeps the current files, C also restores snapshot files, esc cancel"
		if target.Unreversible {
			hint = "bash changes cannot be undone, c keeps code, esc cancel"
		}
		lines = append(lines, b3Fit(t.Faint.Render(hint), width))
	}
	if len(lines) > budget {
		lines = lines[:budget]
	}
	return lines
}

func (r *rewindModal) Footer(env overlay.Env) string {
	if env.Width <= 0 {
		return ""
	}
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	var hints string
	if r.confirm {
		switch {
		case env.Width >= 58:
			hints = "y confirm, c conversation only, esc cancel"
		case env.Width >= 34:
			hints = "y, c convo, esc cancel"
		case env.Width >= 16:
			hints = "y, esc"
		default:
			hints = "y confirm"
		}
		return b3Fit(t.Faint.Render(hints), env.Width)
	}
	switch {
	case env.Width >= 82:
		hints = "enter choose, c conversation only, C code+conversation, j/k move, esc cancel"
	case env.Width >= 52:
		hints = "enter choose, c conversation only, C code+conversation, esc"
	case env.Width >= 34:
		hints = "enter choose, c convo, C code, esc"
	case env.Width >= 16:
		hints = "enter choose, c, C, esc"
	default:
		hints = "enter choose"
	}
	return b3Fit(t.Faint.Render(hints), env.Width)
}

func (r *rewindModal) Cursor(overlay.Env) (overlay.Cursor, bool) {
	return overlay.Cursor{}, false
}

func b3Plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// rewindDoneMsg reports an async rewind result to the UI.
type rewindDoneMsg struct {
	target RewindTarget
	mode   RewindMode
	result agent.RewindResult
	err    error
}

func (m *Model) rewindCommand(target RewindTarget, mode RewindMode) tea.Cmd {
	s := m.session
	ctx := context.WithoutCancel(m.ctx)
	return func() tea.Msg {
		if s == nil || s.Agent == nil {
			return rewindDoneMsg{target: target, mode: mode, err: errors.New("no session")}
		}
		result, err := b3ApplyRewind(ctx, s, target, mode)
		return rewindDoneMsg{target: target, mode: mode, result: result, err: err}
	}
}

func b3ApplyRewind(ctx context.Context, s *session.Session, target RewindTarget, mode RewindMode) (agent.RewindResult, error) {
	if s == nil || s.Agent == nil {
		return agent.RewindResult{}, errors.New("no session")
	}
	if mode == RewindConversationOnly {
		return s.Agent.RewindConversation(ctx, target.Keep)
	}
	if target.Kind != rewindKindMessage {
		return s.Rewind(ctx, target.Index)
	}
	// A conversation target can sit between checkpoints. Truncate to the exact
	// safe boundary first, then restore code up to the checkpoint before it; the
	// checkpoint truncation is clamped to what is left, so it cannot re-add
	// messages the user wanted removed.
	conversation, err := s.Agent.RewindConversation(ctx, target.Keep)
	if err != nil {
		return conversation, err
	}
	checkpoints := s.Agent.Checkpoints()
	if len(checkpoints) == 0 || target.Index >= len(checkpoints)-1 {
		return conversation, nil
	}
	return s.Rewind(ctx, target.Index)
}

func (m *Model) onRewindDone(msg rewindDoneMsg) tea.Cmd {
	if msg.err != nil {
		target, mode := msg.target, msg.mode
		m.addIssue(IssueError, "rewind failed", msg.err.Error(), true, func() tea.Cmd {
			return m.rewindCommand(target, mode)
		})
		return m.animate()
	}
	if m.session != nil && m.session.Agent != nil {
		m.feed.Reset(m.session.Agent.Messages())
		m.view.Reset()
		m.queued = nil
	}

	summary := b3FirstNonEmpty(b3RewindSummary(msg.result), "transcript rewound")
	label := "code + conversation"
	if msg.mode == RewindConversationOnly {
		label = "conversation only"
	}
	m.recordTimeline("rewind", domainRoot, summary, label)
	cmds := []tea.Cmd{m.notify("rewind: "+summary, toastInfo), m.animate()}
	if len(msg.result.Skipped) > 0 {
		m.addIssue(IssueWarn, "rewind skipped some changes",
			strings.Join(msg.result.Skipped, ", "), true, nil)
	}
	return tea.Batch(cmds...)
}

func b3RewindSummary(result agent.RewindResult) string {
	parts := make([]string, 0, 4)
	if result.Checkpoints > 0 {
		parts = append(parts, fmt.Sprintf("%d %s undone", result.Checkpoints, b3Plural(result.Checkpoints, "checkpoint")))
	}
	if len(result.Restored) > 0 {
		parts = append(parts, fmt.Sprintf("%d restored", len(result.Restored)))
	}
	if len(result.Removed) > 0 {
		parts = append(parts, fmt.Sprintf("%d removed", len(result.Removed)))
	}
	if len(result.Skipped) > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", len(result.Skipped)))
	}
	if result.TranscriptTruncated {
		parts = append(parts, "transcript truncated")
	}
	return strings.Join(parts, ", ")
}
