package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/internal/kernel"
)

const ansiReset = "\x1b[0m"

var statuses = map[kernel.Status]struct {
	label string
	rank  int
}{
	kernel.Running: {label: "[running]", rank: 0},
	kernel.Waiting: {label: "[waiting]", rank: 1},
	kernel.Queued:  {label: "[queued]", rank: 2},
}

type theme struct {
	bold    string
	muted   string
	accent  string
	running string
	waiting string
	queued  string
}

func themeFor(color bool) theme {
	if !color {
		return theme{}
	}
	return theme{
		bold:    "\x1b[1m",
		muted:   "\x1b[90m",
		accent:  "\x1b[1;34m",
		running: "\x1b[32m",
		waiting: "\x1b[36m",
		queued:  "\x1b[33m",
	}
}

func colorEnabled(writer io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if force := os.Getenv("CLICOLOR_FORCE"); force != "" && force != "0" {
		return true
	}
	if os.Getenv("CLICOLOR") == "0" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	file, ok := writer.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (theme theme) paint(code, text string) string {
	if code == "" || text == "" {
		return text
	}
	return code + text + ansiReset
}

func (theme theme) cell(code, text string, width int) string {
	gap := strings.Repeat(" ", max(0, width-utf8.RuneCountInString(text)))
	return theme.paint(code, text+gap)
}

func (theme theme) statusColor(status kernel.Status) string {
	switch status {
	case kernel.Running:
		return theme.running
	case kernel.Waiting:
		return theme.waiting
	default:
		return theme.queued
	}
}

type dirGroup struct {
	path    string
	workers []kernel.Snapshot
}

func groupWorkers(snapshots []kernel.Snapshot) []dirGroup {
	byDirectory := map[string][]kernel.Snapshot{}
	for _, snapshot := range snapshots {
		_, isActive := statuses[snapshot.Status]
		if !snapshot.Live || !isActive {
			continue
		}
		byDirectory[snapshot.Cwd] = append(byDirectory[snapshot.Cwd], snapshot)
	}
	groups := make([]dirGroup, 0, len(byDirectory))
	for _, path := range slices.Sorted(maps.Keys(byDirectory)) {
		workers := byDirectory[path]
		slices.SortFunc(workers, func(left, right kernel.Snapshot) int {
			return cmp.Or(
				cmp.Compare(statuses[left.Status].rank, statuses[right.Status].rank),
				cmp.Compare(left.Name, right.Name),
				cmp.Compare(modelLabel(left), modelLabel(right)),
				cmp.Compare(left.Run, right.Run),
				left.Started.Compare(right.Started),
			)
		})
		groups = append(groups, dirGroup{path: path, workers: workers})
	}
	return groups
}

func modelLabel(snapshot kernel.Snapshot) string {
	model := cmp.Or(snapshot.Model, "default")
	if snapshot.Thinking != "" {
		return model + " (" + snapshot.Thinking + ")"
	}
	return model
}

func shortDuration(duration time.Duration) string {
	duration = max(duration, 0)
	switch {
	case duration < time.Minute:
		return fmt.Sprintf("%ds", int(duration/time.Second))
	case duration < time.Hour:
		minutes, seconds := int(duration/time.Minute), int(duration%time.Minute/time.Second)
		if seconds == 0 {
			return fmt.Sprintf("%dm", minutes)
		}
		return fmt.Sprintf("%dm%02ds", minutes, seconds)
	case duration < 24*time.Hour:
		hours, minutes := int(duration/time.Hour), int(duration%time.Hour/time.Minute)
		if minutes == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh%02dm", hours, minutes)
	default:
		days, hours := int(duration/(24*time.Hour)), int(duration%(24*time.Hour)/time.Hour)
		if hours == 0 {
			return fmt.Sprintf("%dd", days)
		}
		return fmt.Sprintf("%dd%02dh", days, hours)
	}
}

func elapsedLabel(snapshot kernel.Snapshot, now time.Time) string {
	if snapshot.Started.IsZero() {
		return "-"
	}
	return shortDuration(now.Sub(snapshot.Started))
}

func pathLabel(path string) string {
	if path == "" {
		return "(no directory)"
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if path == home {
			return "~"
		}
		if rest, ok := strings.CutPrefix(path, home+string(os.PathSeparator)); ok {
			return "~" + string(os.PathSeparator) + rest
		}
	}
	return path
}

func renderStatus(writer io.Writer, snapshots []kernel.Snapshot, theme theme, now time.Time) error {
	groups := groupWorkers(snapshots)
	if len(groups) == 0 {
		_, err := io.WriteString(writer, theme.paint(theme.muted, "No running agents")+"\n")
		return err
	}

	statusWidth, nameWidth, modelWidth := 0, 0, 0
	for _, group := range groups {
		for _, worker := range group.workers {
			statusWidth = max(statusWidth, utf8.RuneCountInString(statuses[worker.Status].label))
			nameWidth = max(nameWidth, utf8.RuneCountInString(worker.Name))
			modelWidth = max(modelWidth, utf8.RuneCountInString(modelLabel(worker)))
		}
	}

	var out strings.Builder
	for _, group := range groups {
		out.WriteString("\n  " + theme.paint(theme.accent, pathLabel(group.path)) + "\n")
		for workerIndex, worker := range group.workers {
			branch := "├──"
			if workerIndex == len(group.workers)-1 {
				branch = "└──"
			}
			out.WriteString("  " + theme.paint(theme.muted, branch) + " " +
				theme.cell(theme.statusColor(worker.Status), statuses[worker.Status].label, statusWidth) + "  " +
				theme.cell(theme.bold, worker.Name, nameWidth) + "  " +
				theme.cell(theme.muted, modelLabel(worker), modelWidth) + " " +
				theme.paint(theme.muted, elapsedLabel(worker, now)) + "\n")
		}
	}
	_, err := io.WriteString(writer, out.String())
	return err
}

func showStatus(writer io.Writer, sessionDir string) error {
	snapshots, err := kernel.Snapshots(sessionDir)
	if err != nil {
		return err
	}
	return renderStatus(writer, snapshots, themeFor(colorEnabled(writer)), time.Now())
}
