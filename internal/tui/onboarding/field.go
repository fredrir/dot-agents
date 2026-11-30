package onboarding

import (
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

type field struct {
	runes    []rune
	cursor   int
	pristine bool
}

func (f *field) set(text string) {
	f.runes = []rune(text)
	f.cursor = len(f.runes)
}

func (f *field) prefill(text string) {
	f.set(text)
	f.pristine = text != ""
}

func (f *field) text() string { return string(f.runes) }

func (f *field) insert(text string) {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	if text == "" {
		return
	}
	if f.pristine {
		f.runes, f.cursor, f.pristine = nil, 0, false
	}
	insert := []rune(text)
	f.runes = slices.Insert(f.runes, f.cursor, insert...)
	f.cursor += len(insert)
}

// edit applies an editing key and reports whether the key was consumed.
func (f *field) edit(msg tea.KeyPressMsg) bool {
	switch msg.String() {
	case "left":
		f.cursor = max(f.cursor-1, 0)
	case "right":
		f.cursor = min(f.cursor+1, len(f.runes))
	case "home", "ctrl+a":
		f.cursor = 0
	case "end", "ctrl+e":
		f.cursor = len(f.runes)
	case "backspace":
		if f.pristine {
			f.runes, f.cursor = nil, 0
		} else if f.cursor > 0 {
			f.runes = slices.Delete(f.runes, f.cursor-1, f.cursor)
			f.cursor--
		}
	case "delete":
		if f.cursor < len(f.runes) {
			f.runes = slices.Delete(f.runes, f.cursor, f.cursor+1)
		}
	case "ctrl+u":
		f.runes, f.cursor = nil, 0
	case "ctrl+w":
		start := f.cursor
		for start > 0 && unicode.IsSpace(f.runes[start-1]) {
			start--
		}
		for start > 0 && !unicode.IsSpace(f.runes[start-1]) {
			start--
		}
		f.runes = slices.Delete(f.runes, start, f.cursor)
		f.cursor = start
	default:
		text := msg.Text
		if text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return false
		}
		f.insert(text)
		return true
	}
	f.pristine = false
	return true
}

func singleLine(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.Join(strings.Fields(text), " ")
}
