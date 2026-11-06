package session

import (
	"context"
	"encoding/json"
	"errors"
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
	k := kernel.New(kernel.Options{
		Team: team, Cwd: opts.Cwd, Socket: socket, Store: opts.Store, Layout: opts.Layout,
		Logger: opts.Logger.With("team", team),
		NewRuntime: func(l kernel.Launcher) runtime.Runtime {
			return native.Runtime{Command: l.Command, Args: l.Args, Init: childInit(opts.Catalog)}
		},
	})
	if err := k.Start(ctx); err != nil {
		return nil, err
	}
	s := &Session{Team: team, kernel: k, done: make(chan struct{})}
	server, err := api.Listen(socket, api.NewHandler(k, func() {}))
	if err != nil {
		k.Shutdown(context.WithoutCancel(ctx))
		return nil, err
	}
	s.server = server
	go func() { _ = server.Serve() }()
	if err := s.attach(ctx, opts, socket); err != nil {
		s.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return s, nil
}

func (s *Session) attach(ctx context.Context, opts Options, socket string) error {
	member, attachment, warnings, err := client.AttachRoot(ctx, client.Dial(socket), client.Root{
		Route: client.Route{
			SessionFile: s.Team, SessionID: s.Team, Cwd: opts.Cwd, Model: opts.Model, Thinking: opts.Thinking,
		},
		SettingsJSON: opts.Catalog.File().Subagents,
		Command:      opts.Executable,
		Args:         []string{AgentCommand},
	})
	if err != nil {
		return err
	}
	root, err := agent.New(ctx, agent.Options{
		Host: member, Attachment: attachment, Models: opts.Catalog, Model: opts.Model, Thinking: opts.Thinking,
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

func childInit(catalog *models.Catalog) func(context.Context, runtime.Spec) (json.RawMessage, error) {
	return func(ctx context.Context, spec runtime.Spec) (json.RawMessage, error) {
		init, err := catalog.Init(ctx, spec.Model)
		if err != nil {
			return nil, errors.Join(errors.New("child credentials"), err)
		}
		return json.Marshal(init)
	}
}
