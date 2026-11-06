package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

type (
	Rect     = uv.Rectangle
	Screen   = uv.Screen
	Drawable = uv.Drawable
)

func Area(x, y, w, h int) Rect { return uv.Rect(x, y, max(w, 0), max(h, 0)) }

// DrawFunc adapts a function to a Drawable window.
type DrawFunc func(scr Screen, area Rect)

func (f DrawFunc) Draw(scr Screen, area Rect) { f(scr, area) }

// Lines is pre-rendered content drawn top-down and clipped to its area.
type Lines []string

func (l Lines) Draw(scr Screen, area Rect) {
	for i, line := range l {
		y := area.Min.Y + i
		if y >= area.Max.Y {
			return
		}
		Line(scr, Area(area.Min.X, y, area.Dx(), 1), line)
	}
}

func Line(scr Screen, area Rect, line string) {
	text := uv.NewStyledString(line)
	if lipgloss.Width(line) > area.Dx() {
		text.Tail = "…"
	}
	text.Draw(scr, area)
}

// Text is a single styled string drawn into its area.
type Text string

func (t Text) Draw(scr Screen, area Rect) { Lines(strings.Split(string(t), "\n")).Draw(scr, area) }

// Split cuts area into stacked rows; a negative height takes what the fixed rows leave.
func Split(area Rect, heights ...int) []Rect {
	fixed, flex := 0, -1
	for i, h := range heights {
		if h < 0 {
			flex = i
			continue
		}
		fixed += h
	}
	rows := make([]Rect, len(heights))
	y := area.Min.Y
	for i, h := range heights {
		if i == flex {
			h = max(area.Dy()-fixed, 0)
		}
		h = min(h, max(area.Max.Y-y, 0))
		rows[i] = Area(area.Min.X, y, area.Dx(), h)
		y += h
	}
	return rows
}

// Inset shrinks area horizontally by pad on both sides.
func Inset(area Rect, pad int) Rect {
	if area.Dx() <= 2*pad {
		return area
	}
	return Area(area.Min.X+pad, area.Min.Y, area.Dx()-2*pad, area.Dy())
}

type Layer struct {
	Area Rect
	View Drawable
}

// Frame composites layers in order onto a reusable cell canvas.
type Frame struct {
	canvas *lipgloss.Canvas
}

func (f *Frame) Render(width, height int, layers ...Layer) string {
	if f.canvas == nil {
		f.canvas = lipgloss.NewCanvas(width, height)
	}
	if f.canvas.Width() != width || f.canvas.Height() != height {
		f.canvas.Resize(width, height)
	}
	f.canvas.Clear()
	for _, layer := range layers {
		if layer.View == nil || layer.Area.Empty() {
			continue
		}
		layer.View.Draw(f.canvas, layer.Area.Intersect(f.canvas.Bounds()))
	}
	return f.canvas.Render()
}
