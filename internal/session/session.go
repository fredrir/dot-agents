package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/google/uuid"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/api"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/models"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/runtime/native"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/tools"
)

const AgentCommand = "agent"

type Options struct {
	Team       string
	Cwd        string
	Model      string
	Thinking   string
	ConfigDir  string
	Executable string
	Layout     paths.Layout
	Store      *store.Store
	Catalog    *models.Catalog
	Logger     *slog.Logger
	Observer   func(agent.Event)
}

// Session is one live conversation: an in-process kernel, its socket, and the root agent attached through it.
type Session struct {
	Team     string
	Agent    *agent.Agent
	Member   *client.Member
	Warnings []string

	kernel *kernel.Kernel
	server *api.Server
	store  *store.Store
	cancel context.CancelFunc
	done   chan struct{}
	err    error
	once   sync.Once
}

func Open(ctx context.Context, opts Options) (*Session, error) {
	team := opts.Team
	if team == "" {
		team = uuid.Must(uuid.NewV7()).String()
	}
	if err := paths.Ensure(opts.Layout.Home, opts.Layout.Logs()); err != nil {
		return nil, err
	}
	socket := opts.Layout.Socket(team)
	rootToken, err := kernel.GenerateRootToken()
	if err != nil {
		return nil, err
	}
	k := kernel.New(kernel.Options{
		Team: team, Cwd: opts.Cwd, Socket: socket, Store: opts.Store, Layout: opts.Layout,
		Logger:    opts.Logger.With("team", team),
		RootToken: rootToken, SettingsJSON: opts.Catalog.File().Subagents,
		Launcher: kernel.Launcher{Command: opts.Executable, Args: []string{AgentCommand}},
		NewRuntime: func(l kernel.Launcher) runtime.Runtime {
			return native.Runtime{Command: l.Command, Args: l.Args, Init: childInit(opts.Catalog)}
		},
	})
	if err := k.Start(ctx); err != nil {
		return nil, err
	}
	s := &Session{Team: team, kernel: k, store: opts.Store, done: make(chan struct{})}
	server, err := api.Listen(socket, api.NewHandler(k, func() {}))
	if err != nil {
		k.Shutdown(context.WithoutCancel(ctx))
		return nil, err
	}
	s.server = server
	go func() { _ = server.Serve() }()
	if err := s.attach(ctx, opts, socket, rootToken); err != nil {
		s.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return s, nil
}

func (s *Session) attach(ctx context.Context, opts Options, socket, rootToken string) error {
	member, attachment, warnings, err := client.AttachRoot(ctx, client.Dial(socket), client.Root{
		Route: client.Route{
			SessionFile: s.Team, SessionID: s.Team, Cwd: opts.Cwd, Model: opts.Model, Thinking: opts.Thinking,
		},
		Token: rootToken,
	})
	if err != nil {
		return err
	}
	root, err := agent.New(ctx, agent.Options{
		Host: transcriptHost{Member: member, store: opts.Store}, Attachment: attachment, Models: opts.Catalog, Model: opts.Model, Thinking: opts.Thinking,
		Session: s.Team, Cwd: opts.Cwd, ConfigDir: opts.ConfigDir, Root: true, Observer: opts.Observer,
		Tools:  tools.Core(tools.Workspace{Cwd: opts.Cwd, Spill: opts.Layout.Spill(s.Team)}),
		Logger: opts.Logger,
	})
	if err != nil {
		return err
	}
	s.Agent, s.Member, s.Warnings = root, member, warnings
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.cancel = cancel
	go func() {
		s.err = root.Run(runCtx)
		close(s.done)
	}()
	return nil
}

// Done closes once the root agent stops; Err then reports why, such as a lost lease.
func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Err() error {
	<-s.done
	return s.err
}

func (s *Session) Close(ctx context.Context) {
	s.once.Do(func() {
		if s.cancel != nil {
			s.cancel()
			<-s.done
		}
		s.kernel.Shutdown(ctx)
		if s.server != nil {
			_ = s.server.Close(ctx)
		}
	})
}

// SetMode sets the execution mode for the root agent and the whole team. New
// children start in that mode and live native children receive the change, so
// plan mode blocks mutations and delegation team-wide. Smart, normal, plan and
// auto are accepted. Invalid modes are rejected without changing either side.
func (s *Session) SetMode(mode string) error {
	parsed, valid := agent.ParseMode(mode)
	if !valid {
		return fmt.Errorf("unknown execution mode %q", mode)
	}
	if err := s.kernel.SetMode(string(parsed)); err != nil {
		return err
	}
	if s.Agent != nil {
		s.Agent.SetMode(parsed)
	}
	return nil
}

// Mode reports the team's current execution mode.
func (s *Session) Mode() string { return s.kernel.Mode() }

// transcriptHost gives the root agent's kernel host the optional transcript
// truncation hook, so Agent.Rewind also deletes persisted rows. Root transcripts
// start at seq 1 and stay contiguous, which is exactly the afterSeq that
// Agent.Rewind derives from the checkpoint's message index.
type transcriptHost struct {
	*client.Member
	store *store.Store
}

func (h transcriptHost) TruncateTranscript(ctx context.Context, session string, afterSeq int64) error {
	if h.store == nil {
		return errors.New("transcript store is not available")
	}
	return h.store.TruncateTranscript(ctx, session, afterSeq)
}

// Rewind undoes root-agent checkpoints after index and truncates the root
// session's persisted transcript to match. The agent host above normally
// already persists the truncation; this helper is the fallback for hosts that
// cannot truncate, computing the seq from the live store.
func (s *Session) Rewind(ctx context.Context, index int) (agent.RewindResult, error) {
	total := len(s.Agent.Messages())
	result, err := s.Agent.RewindContext(ctx, index)
	if err != nil {
		return result, err
	}
	if result.Checkpoints == 0 || result.TranscriptTruncated || s.store == nil {
		return result, nil
	}
	last, err := s.store.Q().LastTranscriptSeq(ctx, s.Team)
	if err != nil {
		return result, fmt.Errorf("transcript seq: %w", err)
	}
	afterSeq := last - int64(total-result.Messages)
	if afterSeq < 0 {
		afterSeq = 0
	}
	if err := s.store.TruncateTranscript(ctx, s.Team, afterSeq); err != nil {
		return result, err
	}
	result.TranscriptTruncated = true
	result.TranscriptSeq = afterSeq
	return result, nil
}

func childInit(catalog *models.Catalog) func(context.Context, runtime.Spec) (json.RawMessage, error) {
	return func(ctx context.Context, spec runtime.Spec) (json.RawMessage, error) {
		init, err := catalog.Init(ctx, spec.Model)
		if err != nil {
			return nil, errors.Join(errors.New("child credentials"), err)
		}
		return json.Marshal(init)
	}
}
