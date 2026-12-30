package kernel

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/instructions"
)

type Task struct {
	Working bool
	Failed  bool
	Text    string
	Started time.Time
	Updated time.Time
}

func taskID(name string, run int) string { return name + "#" + strconv.Itoa(run) }

func parseTask(id string) (name string, run int) {
	name, number, _ := strings.Cut(id, "#")
	run, _ = strconv.Atoi(number)
	return name, run
}

func (k *Kernel) Task(id string, send func(Task) error) error {
	k.mu.Lock()
	task, taken, err := k.task(id)
	k.mu.Unlock()
	if err != nil {
		return err
	}
	err = send(task)
	k.mu.Lock()
	defer k.mu.Unlock()
	if err != nil {
		k.lead.Inbox = append(taken, k.lead.Inbox...)
	}
	k.save()
	return nil
}

func (k *Kernel) task(id string) (task Task, taken []Message, err error) {
	name, run := parseTask(id)
	a, err := k.find(name)
	if errors.Is(err, errTaken) {
		a = &agent{}
		a.job, err = k.read(name)
	}
	if err != nil || run < 1 || run > a.Run {
		return Task{}, nil, fmt.Errorf("unknown task %q", id)
	}
	task = Task{Failed: a.Failed, Text: a.Report, Started: a.Started, Updated: a.Ended}
	unread := slices.IndexFunc(k.lead.Inbox, func(m Message) bool { return m.From == name && m.Run == run })
	switch {
	case unread >= 0:
		taken = []Message{k.lead.Inbox[unread]}
		k.lead.Inbox = slices.Delete(k.lead.Inbox, unread, unread+1)
		task.Failed, task.Text = taken[0].Failed, taken[0].Text
	case run < a.Run || run == a.read:
		task.Failed, task.Text = false, instructions.Fill(instructions.AlreadyRead, "name", name)
	case !a.idle():
		task.Working, task.Text, task.Updated = true, a.line(), time.Now()
	}
	return task, taken, nil
}

func (k *Kernel) CancelTask(id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	name, run := parseTask(id)
	a := k.byName[name]
	if a == nil || run < 1 || run > a.Run {
		return fmt.Errorf("unknown task %q", id)
	}
	if run == a.Run && !a.idle() {
		k.interrupt(a)
	}
	return nil
}

func (k *Kernel) Progress() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var lines []string
	for _, a := range k.agents[1:] {
		if !a.idle() {
			lines = append(lines, a.Name+": "+a.line())
		}
	}
	return strings.Join(lines, "; ")
}

func (a *agent) line() string {
	doing := strings.TrimSpace(string(a.Status) + " " + a.tool)
	return fmt.Sprintf("%s, %d turns, ↑%dk ↓%dk", doing, a.turns, a.input/1000, a.output/1000)
}
