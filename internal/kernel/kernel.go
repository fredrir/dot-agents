// Package kernel runs one lead's workers and passes messages between them. All state is in
// memory and ends with the lead's session.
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
)

type Options struct {
	Config config.Config
	// Pi is the command that starts pi. Its settings load the dot-agents extension in workers too.
	Pi  []string
	Cwd string
	// SessionDir holds the workers' pi sessions and their long answers.
	SessionDir string
	Socket     string
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

type Status string

const (
	Queued  Status = "queued"
	Running Status = "running"
	Waiting Status = "waiting"
	Idle    Status = "idle"
)

type agent struct {
	id, name string
	parent   *agent
	depth    int
	cwd      string
	model    string
	thinking string

	// The rest is guarded by Kernel.mu.
	sessionFile string
	status      Status
	tool        string
	turns       int
	input       int64
	output      int64
	inbox       []string
	// alive is true while a goroutine looks after this worker.
	alive bool
	// held keeps the inbox back after an interrupt, until somebody sends a message.
	held bool
	// interrupted is true from an interrupt until the work it should end has ended.
	interrupted bool
	// waiting is true while wait_agent owns the inbox. woken ends the wait.
	waiting bool
	woken   bool
	// hasSlot is true while the worker may call models.
	hasSlot bool
}

// ready says whether the agent has messages it should work on.
func (a *agent) ready() bool { return len(a.inbox) > 0 && !a.held }

func (a *agent) takeInbox() string {
	messages := strings.Join(a.inbox, "\n\n")
	a.inbox = nil
	return messages
}

type Kernel struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	lead   *agent

	mu sync.Mutex
	// changed is closed and replaced whenever anything below has changed.
	changed chan struct{}
	byID    map[string]*agent
	byName  map[string]*agent
	agents  []*agent
	free    int
	queue   []*agent
}

func New(opts Options) *Kernel {
	ctx, cancel := context.WithCancel(context.Background())
	k := &Kernel{
		opts: opts, ctx: ctx, cancel: cancel,
		byID: map[string]*agent{}, byName: map[string]*agent{}, free: opts.Config.Concurrency,
		changed: make(chan struct{}),
	}
	k.lead = &agent{name: LeadName, cwd: opts.Cwd, status: Idle}
	k.add(k.lead)
	return k
}

func (k *Kernel) LeadID() string { return k.lead.id }

// Close stops all workers and waits for them.
func (k *Kernel) Close() {
	k.mu.Lock()
	k.cancel()
	k.mu.Unlock()
	k.wg.Wait()
}

func (k *Kernel) add(a *agent) {
	a.id = rand.Text()
	k.byID[a.id] = a
	k.byName[a.name] = a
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

// spawn adds a worker below parent and gives it its first message.
func (k *Kernel) spawn(parent *agent, name string, worker *agent, task func(name string) string) (string, error) {
	if !validName.MatchString(name) || name == LeadName {
		return "", fmt.Errorf("invalid name %q: use letters, digits, - and _, and not %q", name, LeadName)
	}
	if parent.depth >= k.opts.Config.MaxDepth {
		return "", fmt.Errorf("you cannot start workers: maxDepth is %d", k.opts.Config.MaxDepth)
	}
	if info, err := os.Stat(worker.cwd); err != nil || !info.IsDir() {
		return "", fmt.Errorf("cwd is not a directory: %s", worker.cwd)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if parent != k.lead {
		name = parent.name + "/" + name
	}
	if k.byName[name] != nil {
		return "", fmt.Errorf("%s already exists; choose another name, or continue it with send_message", name)
	}
	worker.name, worker.parent, worker.depth, worker.status = name, parent, parent.depth+1, Idle
	k.add(worker)
	k.deliver(worker, task(name))
	return name, nil
}

// deliver puts a message in an agent's inbox and starts the agent if it is not running. It must
// be called with k.mu held.
func (k *Kernel) deliver(to *agent, message string) {
	to.inbox = append(to.inbox, text.Clean(message))
	if to != k.lead && !to.alive && to.ready() && k.ctx.Err() == nil {
		to.alive = true
		k.wg.Go(func() { k.live(to) })
	}
	k.signal()
}

// signal must be called with k.mu held.
func (k *Kernel) signal() {
	close(k.changed)
	k.changed = make(chan struct{})
}

// sleep waits until something has changed, and reports whether the timeout came first. It must
// be called with k.mu held, and lets go of it while it waits.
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

// interrupt stops an agent and everyone below it, and returns the names of those that were
// working. It must be called with k.mu held. Messages they have not seen stay in their inbox.
func (k *Kernel) interrupt(target *agent) []string {
	var names []string
	for _, a := range k.agents {
		if a != target && !below(a, target) {
			continue
		}
		if a.status != Idle || a.ready() {
			a.interrupted = true
			names = append(names, a.name)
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

// Wake ends the agent's wait_agent call, if one is running.
func (k *Kernel) Wake(id string) error {
	a, err := k.agent(id)
	if err != nil {
		return err
	}
	k.update(func() { a.woken = true })
	return nil
}

// SetLeadBusy says whether the lead is in a run.
func (k *Kernel) SetLeadBusy(busy bool) {
	k.update(func() {
		k.lead.status = Idle
		if busy {
			k.lead.status = Running
		}
	})
}

// othersBusy says whether anyone else may still send this agent something. Agents that only
// wait do not count, or they could wait for each other forever. It must be called with k.mu held.
func (k *Kernel) othersBusy(than *agent) bool {
	for _, a := range k.agents {
		if a != than && (a.status == Queued || a.status == Running || a.ready()) {
			return true
		}
	}
	return false
}

func (k *Kernel) saveAnswer(a *agent, answer string) (string, error) {
	file, err := os.CreateTemp(k.opts.SessionDir, strings.ReplaceAll(a.name, "/", ".")+"-*.md")
	if err != nil {
		return "", err
	}
	_, err = file.WriteString(answer)
	return file.Name(), errors.Join(err, file.Close())
}
