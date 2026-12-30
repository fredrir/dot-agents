package kernel

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/config"
	"github.com/fredrir/dot-agents/internal/text"
)

const (
	LeadName = "lead"

	EnvSocket = "DOT_AGENTS_SOCKET"
	EnvAgent  = "DOT_AGENTS_AGENT"
	EnvOwner  = "DOT_AGENTS_OWNER"
)

type Options struct {
	Config     config.Config
	Pi         []string
	Cwd        string
	Owner      string
	SessionDir string
	Socket     string
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

type Status string

const (
	Queued      Status = "queued"
	Running     Status = "running"
	Waiting     Status = "waiting"
	Idle        Status = "idle"
	Interrupted Status = "interrupted"
)

// Message is one text on its way to an agent. Run is set on a report: the run of From that it ends.
// Quiet is set when the lead need not be told: a task delivers it, or it is about an earlier session.
type Message struct {
	From   string    `json:"from,omitempty"`
	Sent   time.Time `json:"sent,omitzero"`
	Run    int       `json:"run,omitempty"`
	Failed bool      `json:"failed,omitempty"`
	Quiet  bool      `json:"quiet,omitempty"`
	Text   string    `json:"text"`
}

type agent struct {
	job
	saved  job
	lock   *os.File
	id     string
	parent *agent
	depth  int

	tool        string
	turns       int
	input       int64
	output      int64
	sent        []Message
	read        int
	task        int
	alive       bool
	held        bool
	interrupted bool
	waiting     bool
	woken       bool
	hasSlot     bool
}

func (a *agent) ready() bool { return len(a.Inbox) > 0 && !a.held }

func (a *agent) idle() bool { return a.Status == Idle || a.Status == Interrupted }

func (a *agent) enter(status Status) {
	if a.idle() {
		a.Run++
		a.Started = time.Now()
	}
	a.Status = status
}

func (a *agent) end(status Status, report string, failed bool) {
	a.Status, a.Report, a.Failed, a.Ended = status, report, failed, time.Now()
}

func (a *agent) report() Message {
	return Message{From: a.Name, Run: a.Run, Failed: a.Failed, Quiet: a.task == a.Run, Text: a.Report}
}

func (a *agent) takeInbox() string {
	texts := make([]string, len(a.Inbox))
	for i, message := range a.Inbox {
		texts[i] = message.Text
	}
	a.Inbox = nil
	return strings.Join(texts, "\n\n")
}

type Kernel struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	lead   *agent

	mu      sync.Mutex
	modelsM sync.Mutex
	models  []string
	changed chan struct{}
	byID    map[string]*agent
	byName  map[string]*agent
	agents  []*agent
	free    int
	queue   []*agent
}

func New(opts Options) (*Kernel, error) {
	ctx, cancel := context.WithCancel(context.Background())
	k := &Kernel{
		opts: opts, ctx: ctx, cancel: cancel,
		byID: map[string]*agent{}, byName: map[string]*agent{}, free: opts.Config.Concurrency,
		changed: make(chan struct{}),
	}
	k.lead = &agent{job: job{Name: LeadName, Cwd: opts.Cwd, Status: Idle}}
	k.add(k.lead)
	return k, k.restore()
}

func (k *Kernel) LeadID() string { return k.lead.id }

func (k *Kernel) Close() {
	k.mu.Lock()
	k.cancel()
	k.mu.Unlock()
	k.wg.Wait()
}

func (k *Kernel) add(a *agent) {
	a.id, a.Owner = rand.Text(), k.opts.Owner
	k.byID[a.id] = a
	k.byName[a.Name] = a
	k.agents = append(k.agents, a)
}

func (k *Kernel) agent(id string) (*agent, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if a := k.byID[id]; a != nil {
		return a, nil
	}
	return nil, fmt.Errorf("unknown agent id")
}

func (k *Kernel) spawn(parent *agent, name string, worker *agent, task func(name string) string) (string, error) {
	if !validName.MatchString(name) || name == LeadName {
		return "", fmt.Errorf("invalid name %q: use letters, digits, - and _, and not %q", name, LeadName)
	}
	if parent.depth >= k.opts.Config.MaxDepth {
		return "", fmt.Errorf("you cannot start workers: maxDepth is %d", k.opts.Config.MaxDepth)
	}
	if info, err := os.Stat(worker.Cwd); err != nil || !info.IsDir() {
		return "", fmt.Errorf("cwd is not a directory: %s", worker.Cwd)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if parent != k.lead {
		name = parent.Name + "/" + name
	}
	if k.byName[name] != nil {
		return "", fmt.Errorf(alreadyExists, name)
	}
	worker.Name, worker.parent, worker.depth, worker.Status = name, parent, parent.depth+1, Idle
	if err := k.create(worker); err != nil {
		return "", err
	}
	k.add(worker)
	k.deliver(worker, Message{From: parent.Name, Text: task(name)})
	return name, nil
}

func (k *Kernel) deliver(to *agent, message Message) {
	message.Text, message.Sent = text.Clean(message.Text), time.Now()
	to.Inbox = append(to.Inbox, message)
	if to != k.lead && to.ready() && k.ctx.Err() == nil {
		if to.idle() {
			to.enter(Queued)
		}
		if !to.alive {
			to.alive = true
			k.wg.Go(func() { k.live(to) })
		}
	}
	k.signal()
}

func (k *Kernel) signal() {
	k.save()
	close(k.changed)
	k.changed = make(chan struct{})
}

func (k *Kernel) sleep(ctx context.Context, timeout <-chan time.Time) bool {
	changed := k.changed
	k.mu.Unlock()
	defer k.mu.Lock()
	select {
	case <-changed:
	case <-ctx.Done():
	case <-k.ctx.Done():
	case <-timeout:
		return true
	}
	return false
}

func (k *Kernel) update(change func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	change()
	k.signal()
}

func (k *Kernel) interrupt(target *agent) []string {
	var names []string
	for _, a := range k.agents {
		if a != target && !below(a, target) {
			continue
		}
		if !a.idle() || a.ready() {
			a.interrupted = true
			names = append(names, a.Name)
		}
		a.held = true
	}
	k.signal()
	return names
}

func below(a, ancestor *agent) bool {
	for a = a.parent; a != nil; a = a.parent {
		if a == ancestor {
			return true
		}
	}
	return false
}

func (k *Kernel) Wake(id string) error {
	a, err := k.agent(id)
	if err != nil {
		return err
	}
	k.update(func() { a.woken = true })
	return nil
}

func (k *Kernel) SetLeadBusy(busy bool) {
	k.update(func() {
		k.lead.Status = Idle
		if busy {
			k.lead.Status = Running
		}
	})
}

func (k *Kernel) othersBusy(than *agent) bool {
	for _, a := range k.agents {
		if a != than && (a.Status == Queued || a.Status == Running || a.ready()) {
			return true
		}
	}
	return false
}

func (k *Kernel) saveAnswer(a *agent, answer string) (string, error) {
	file, err := os.CreateTemp(k.dir(a.Name), "answer-*.md")
	if err != nil {
		return "", err
	}
	_, err = file.WriteString(answer)
	return file.Name(), errors.Join(err, file.Close())
}
