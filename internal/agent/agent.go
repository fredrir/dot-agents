package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tools"
)

const thinkingOff = "off"

type Options struct {
	Host       Host
	Attachment Attachment
	Models     Models
	Model      string
	Thinking   string
	Session    string
	Cwd        string
	ConfigDir  string
	Tools      []tools.Tool
	Root       bool
	Mode       Mode
	Approvals  Approvals
	Observer   func(Event)
	Logger     *slog.Logger
	// ApprovalTimeout bounds how long a tool call waits for a decision. Zero
	// uses defaultApprovalTimeout (ten minutes).
	ApprovalTimeout time.Duration
	// ReadOnlyWorkers bounds how many read-only tool calls from one reply run at
	// the same time. Zero uses the default and one keeps the sequential path;
	// calls that can mutate or delegate always run one at a time.
	ReadOnlyWorkers int
	// ContextWindow is the fallback window when a resolved model declares none.
	// Zero uses defaultContextWindow (128k).
	ContextWindow int64
	// ReserveTokens overrides the context kept free before auto-compaction.
	// Zero uses max(16k, window/10).
	ReserveTokens int64
	// KeepTokens overrides how many recent tokens stay exact after compaction.
	// Zero uses 20k.
	KeepTokens int64
}

type Agent struct {
	host            Host
	session         string
	root            bool
	identity        string
	cwd             string
	observe         func(Event)
	log             *slog.Logger
	models          Models
	toolbox         toolbox
	prompt          Prompt
	receipts        chan []byte
	readOnlyWorkers int

	mu              sync.Mutex
	messages        []llm.Message
	queue           []llm.Message
	model           llm.Model
	thinking        string
	mode            Mode
	approvals       Approvals
	approvalTimeout time.Duration
	pending         map[string]*pendingApproval
	pendingOrder    []string
	grants          []Grant
	denials         int
	denialsTurn     int
	paused          bool
	checkpoints     []checkpoint
	snapshotCount   int
	snapshotBytes   int
	usage           llm.Usage
	running         bool
	cancel          context.CancelFunc
	typed           chan struct{}
	kick            chan struct{}
	fatal           error
	stop            context.CancelFunc

	// Context governor state. Messages stay append-only; compaction is a
	// model-facing summary plus a boundary, so Messages and rewind keep the
	// full ledger.
	contextWindow int64
	reserveTokens int64
	keepTokens    int64
	systemTokens  int64
	toolTokens    int64
	compaction    *compactionState
	contextGen    uint64
	usageIndex    int
	usageModel    string
	tokenRef      string
	tokenTokens   []int64
	tokenPrefix   []int64
}

func New(ctx context.Context, opts Options) (*Agent, error) {
	history, err := opts.Host.ReadTranscript(ctx, opts.Session)
	if err != nil {
		return nil, fmt.Errorf("load transcript: %w", err)
	}
	model, err := opts.Models.Resolve(cmp.Or(opts.Model, lastModel(history)))
	if err != nil && opts.Model == "" {
		model, err = opts.Models.Resolve("")
	}
	if err != nil {
		return nil, err
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	observe := opts.Observer
	if observe == nil {
		observe = func(Event) {}
	}
	workers := opts.ReadOnlyWorkers
	if workers < 1 {
		workers = defaultReadOnlyWorkers
	}
	a := &Agent{
		host: opts.Host, session: opts.Session, root: opts.Root, identity: opts.Attachment.Identity,
		cwd:     opts.Cwd,
		observe: observe, log: logger, models: opts.Models,
		toolbox:  newToolbox(opts.Tools, opts.Attachment.Tools),
		prompt:   BuildPrompt(opts.Cwd, opts.ConfigDir, opts.Attachment.SystemPrompt),
		receipts: make(chan []byte, 1), readOnlyWorkers: workers,
		messages: history, model: model, thinking: normalizeThinking(opts.Thinking),
		mode: normalizeMode(opts.Mode), approvals: opts.Approvals,
		approvalTimeout: normalizeApprovalTimeout(opts.ApprovalTimeout),
		pending:         map[string]*pendingApproval{},
		typed:           make(chan struct{}), kick: make(chan struct{}, 1),
		contextWindow: opts.ContextWindow, reserveTokens: opts.ReserveTokens, keepTokens: opts.KeepTokens,
	}
	a.systemTokens = textTokens(a.prompt.System)
	a.toolTokens = toolTokens(a.toolbox.specs)
	a.usage, a.usageIndex, a.usageModel = lastUsageInfo(history)
	a.tokenRef = model.Ref
	a.tokenTokens = make([]int64, 0, len(history))
	a.tokenPrefix = []int64{0}
	a.loadCompaction(ctx)
	return a, nil
}

// Run drives turns until ctx ends or the lease is lost.
func (a *Agent) Run(ctx context.Context) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	a.mu.Lock()
	a.stop = stop
	a.mu.Unlock()
	if err := a.introduce(ctx); err != nil {
		return err
	}
	var background sync.WaitGroup
	background.Go(func() { a.deliver(ctx) })
	background.Go(func() { a.recordRequests(ctx) })
	defer background.Wait()
	a.wake()
	for {
		select {
		case <-ctx.Done():
			return a.failure()
		case <-a.kick:
		}
		for a.hasQueue() && ctx.Err() == nil {
			if err := a.turn(ctx); err != nil {
				a.fail(err)
				return err
			}
		}
	}
}

func (a *Agent) introduce(ctx context.Context) error {
	if !a.root || a.identity == "" || slices.ContainsFunc(a.Messages(), isIdentity) {
		return nil
	}
	return a.commit(ctx, llm.UserText(llm.OriginIdentity, "", a.identity))
}

func isIdentity(message llm.Message) bool { return message.Origin == llm.OriginIdentity }

// Submit queues input; a working agent sees it at its next step and an idle one starts a turn.
func (a *Agent) Submit(message llm.Message) {
	if message.Time == 0 {
		message.Time = time.Now().UnixMilli()
	}
	a.mu.Lock()
	a.queue = append(a.queue, message)
	if message.Origin == llm.OriginTyped {
		close(a.typed)
		a.typed = make(chan struct{})
	}
	a.mu.Unlock()
	a.wake()
}

// Abort stops the current turn and hands typed input that never reached the model back to the caller.
func (a *Agent) Abort() {
	a.mu.Lock()
	if a.cancel == nil {
		a.mu.Unlock()
		return
	}
	a.cancel()
	var restored []string
	kept := a.queue[:0]
	for _, message := range a.queue {
		if message.Origin == llm.OriginTyped {
			restored = append(restored, message.Text())
			continue
		}
		kept = append(kept, message)
	}
	a.queue = kept
	a.mu.Unlock()
	if len(restored) > 0 {
		a.observe(Event{Kind: EventRestored, Texts: restored})
	}
}

func (a *Agent) SetModel(ref string) error {
	model, err := a.models.Resolve(ref)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.model = model
	a.contextGen++
	a.mu.Unlock()
	return nil
}

func (a *Agent) SetThinking(level string) error {
	if !slices.Contains(config.ThinkingLevels(), level) {
		return fmt.Errorf("unknown thinking level %s", level)
	}
	a.mu.Lock()
	a.thinking = level
	a.mu.Unlock()
	return nil
}

func (a *Agent) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Status{
		Running: a.running, Model: a.model, Thinking: a.thinking, Usage: a.usage, Queued: len(a.queue),
		Mode: a.mode, Context: a.estimateLocked(a.model),
	}
}

func (a *Agent) Messages() []llm.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.messages)
}

func (a *Agent) Session() string { return a.session }

func (a *Agent) wake() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

func (a *Agent) hasQueue() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.queue) > 0
}

func (a *Agent) fail(err error) {
	a.mu.Lock()
	first := a.fatal == nil
	if first {
		a.fatal = err
	}
	stop := a.stop
	a.mu.Unlock()
	if !first {
		return
	}
	if stop != nil {
		stop()
	}
	if errors.Is(err, ErrLost) {
		a.observe(Event{Kind: EventLost, Err: err})
	}
}

func (a *Agent) failure() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.fatal
}

// commit appends messages to the transcript, persisting even when the turn was aborted.
func (a *Agent) commit(ctx context.Context, messages ...llm.Message) error {
	for i := range messages {
		if messages[i].Time == 0 {
			messages[i].Time = time.Now().UnixMilli()
		}
	}
	if err := a.host.AppendTranscript(context.WithoutCancel(ctx), a.session, messages...); err != nil {
		return fmt.Errorf("persist transcript: %w", err)
	}
	a.mu.Lock()
	a.messages = append(a.messages, messages...)
	a.contextGen++
	a.mu.Unlock()
	for _, message := range messages {
		a.observe(Event{Kind: EventMessage, Message: message})
	}
	return nil
}

func normalizeThinking(level string) string {
	if slices.Contains(config.ThinkingLevels(), level) {
		return level
	}
	return thinkingOff
}

func normalizeApprovalTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return defaultApprovalTimeout
	}
	return timeout
}

func lastModel(messages []llm.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == llm.RoleAssistant && messages[i].Model != "" {
			return messages[i].Model
		}
	}
	return ""
}

func lastUsage(messages []llm.Message) llm.Usage {
	usage, _, _ := lastUsageInfo(messages)
	return usage
}

func lastUsageInfo(messages []llm.Message) (llm.Usage, int, string) {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Usage != nil {
			return *messages[i].Usage, i, messages[i].Model
		}
	}
	return llm.Usage{}, -1, ""
}
