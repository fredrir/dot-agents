package app

import (
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	// defaultColumnWidth is the reading column when preferences leave it open.
	defaultColumnWidth = 108
	// minColumnWidth keeps prose readable on large terminals.
	minColumnWidth = 40
	// sidePadding is the smallest margin on either side of the column.
	sidePadding = 2
	// maxIssueLines caps the persistent failure banner.
	maxIssueLines = 3
	// shortHeight hides optional chrome rows below this terminal height.
	shortHeight = 10
)

// Layout is the screen geometry shared by every row. Tests use it to assert
// bounds at many terminal sizes.
type Layout struct {
	Width, Height int
	Column        ui.Rect
	Body          ui.Rect
	Failures      ui.Rect
	Activity      ui.Rect
	RuleTop       ui.Rect
	Composer      ui.Rect
	RuleBottom    ui.Rect
	Footer        ui.Rect
	InputHeight   int
}

// layout computes the current screen geometry.
func (m *Model) layout() Layout {
	return computeLayout(m.width, m.height, m.display.Width, m.input.Height(), len(m.issues))
}

// Layout returns the geometry render would use at the current size.
func (m *Model) Layout() Layout { return m.layout() }

// computeLayout splits the centered column into transcript, failures, activity,
// composer and footer rows.
//
// Fixed rows are allocated bottom-up so composer and footer survive very short
// terminals; the body takes the rest. Optional rows disappear as height shrinks:
// the activity line below 10 rows, the top rule below 8, the bottom rule below
// 6. Widths below 24 still render without panicking, with the composer and
// footer kept as long as there is room.
func computeLayout(width, height, preferred, inputHeight, issues int) Layout {
	layout := Layout{Width: width, Height: height}
	if width <= 0 || height <= 0 {
		return layout
	}
	columnWidth := readingWidth(preferred, width)
	x := max((width-columnWidth)/2, 0)
	layout.Column = ui.Area(x, 0, columnWidth, height)

	remaining := height
	footer := 0
	if remaining > 0 {
		footer = 1
		remaining--
	}
	input := max(inputHeight, 1)
	composer := 0
	if remaining > 0 {
		composer = min(input, remaining)
		remaining -= composer
	}
	ruleBottom := 0
	if remaining > 0 && height >= 6 {
		ruleBottom = 1
		remaining--
	}
	ruleTop := 0
	if remaining > 0 && height >= 8 {
		ruleTop = 1
		remaining--
	}
	activity := 0
	if remaining > 0 && height >= shortHeight {
		activity = 1
		remaining--
	}
	failures := 0
	if issues > 0 && remaining > 1 {
		failures = min(min(issues, maxIssueLines), max(remaining-1, 0))
		remaining -= failures
	}
	body := max(remaining, 0)

	y := layout.Column.Min.Y
	layout.Body = ui.Area(layout.Column.Min.X, y, columnWidth, body)
	y += body
	layout.Failures = ui.Area(layout.Column.Min.X, y, columnWidth, failures)
	y += failures
	layout.Activity = ui.Area(layout.Column.Min.X, y, columnWidth, activity)
	y += activity
	layout.RuleTop = ui.Area(layout.Column.Min.X, y, columnWidth, ruleTop)
	y += ruleTop
	layout.Composer = ui.Area(layout.Column.Min.X, y, columnWidth, composer)
	y += composer
	layout.RuleBottom = ui.Area(layout.Column.Min.X, y, columnWidth, ruleBottom)
	y += ruleBottom
	layout.Footer = ui.Area(layout.Column.Min.X, y, columnWidth, footer)
	layout.InputHeight = composer
	return layout
}

// clamp limits value to [low, high]; high is expected to be >= low.
func clamp(value, low, high int) int {
	if high < low {
		return low
	}
	return min(max(value, low), high)
}
