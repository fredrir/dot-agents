// Package kernel runs one lead's workers and passes messages between them. All state is in
// memory and ends with the lead's session.
package kernel

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/fredrir/dot-agents/config"
	"github.com/fredrir/dot-agents/internal/pi"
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
	id, name    string
	parent      *agent
	depth       int
	cwd         string
	model       string
	thinking    string
	sessionID   string
	sessionFile string

	// The rest is guarded by Kernel.mu.
	status  Status
	tool    string
	turns   int
	input   int64
	output  int64
	answers int
	inbox   []string
	// changed is closed and replaced whenever something this agent may wait for has happened.
	changed chan struct{}
	// alive is true while a goroutine works off the inbox.
	alive bool
	// waiting is true while wait_agent owns the inbox.
	waiting bool
	woken   bool
	// slot is nil if the worker has not asked for one, and closed once it has it.
	slot chan struct{}
	proc *pi.Process
	// interrupted asks supervise to abort the current run.
	interrupted bool
	// ctx covers the work the agent is queued for or doing. cancel ends it before pi has started.
	ctx    context.Context
	cancel context.CancelFunc
}

func (a *agent) signal() {
	close(a.changed)
	a.changed = make(chan struct{})
}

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

	mu     sync.Mutex
	byID   map[string]*agent
	byName map[string]*agent
	agents []*agent
	free   int
	queue  []*agent
}

func New(opts Options) *Kernel {
	ctx, cancel := context.WithCancel(context.Background())
	k := &Kernel{
		opts: opts, ctx: ctx, cancel: cancel,
		byID: map[string]*agent{}, byName: map[string]*agent{}, free: opts.Config.Concurrency,
	}
	k.lead = &agent{name: LeadName, cwd: opts.Cwd, status: Running}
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
	a.changed = make(chan struct{})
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
	worker.sessionID = strings.ReplaceAll(name, "/", ".") + "-" + strings.ToLower(rand.Text()[:8])
	k.add(worker)
	k.deliver(worker, task(name))
	return name, nil
}

// deliver puts a message in an agent's inbox and starts the agent if it is idle. It must be
// called with k.mu held.
func (k *Kernel) deliver(to *agent, message string) {
	if k.ctx.Err() != nil {
		return
	}
	to.inbox = append(to.inbox, text.Clean(message))
	if to != k.lead && !to.alive {
		to.alive = true
		k.schedule(to)
		k.wg.Go(func() { k.live(to) })
	}
	to.signal()
	k.lead.signal()
}

func (k *Kernel) interrupt(a *agent) {
	k.mu.Lock()
	defer k.mu.Unlock()
	a.inbox = nil
	a.woken = true
	if a.proc != nil {
		a.interrupted = true
	} else {
		a.cancel()
	}
	a.signal()
}

// Wake ends the agent's wait_agent call, if one is running.
func (k *Kernel) Wake(id string) error {
	a, err := k.agent(id)
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	a.woken = true
	a.signal()
	return nil
}

func (k *Kernel) saveAnswer(a *agent, answer string) (string, error) {
	k.mu.Lock()
	a.answers++
	name := fmt.Sprintf("%s-answer-%d.md", a.sessionID, a.answers)
	k.mu.Unlock()
	path := filepath.Join(k.opts.SessionDir, name)
	return path, os.WriteFile(path, []byte(answer), 0o600)
}
