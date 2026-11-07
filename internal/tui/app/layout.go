package app

import (
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	defaultColumnWidth = 108
	minColumnWidth = 40
	sidePadding = 2
	maxIssueLines = 3
	shortHeight = 10
)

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

func (m *Model) layout() Layout {
	return computeLayout(m.width, m.height, m.display.Width, m.input.Height(), len(m.issues))
}

func (m *Model) Layout() Layout { return m.layout() }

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
	failures := 0
	ruleBottom, ruleTop, activity := 0, 0, 0
	if issues > 0 && height == 2 && remaining == 1 {
		failures, remaining = 1, 0
	} else {
		if remaining > 0 {
			composer = min(input, remaining)
			remaining -= composer
		}
		ruleBottom = 0
		if remaining > 0 && height >= 6 {
			ruleBottom = 1
			remaining--
		}
		ruleTop = 0
		if remaining > 0 && height >= 8 {
			ruleTop = 1
			remaining--
		}
		activity = 0
		if remaining > 0 && height >= shortHeight {
			activity = 1
			remaining--
		}
		if issues > 0 && remaining > 0 {
			limit := min(issues, maxIssueLines)
			if remaining > 1 {
				failures = min(limit, remaining-1)
			} else {
				failures = min(limit, remaining)
			}
			remaining -= failures
		}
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

func clamp(value, low, high int) int {
	if high < low {
		return low
	}
	return min(max(value, low), high)
}
