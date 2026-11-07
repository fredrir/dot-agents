package client

import (
	"context"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/llm"
)

type AgentView struct {
	ID            string
	Name          string
	Parent        string
	Status        string
	Description   string
	CurrentTool   string
	Turns         int64
	ToolCalls     int64
	Usage         llm.Usage
	ContextTokens int64
	Depth         int32
	Session       string
	LastError     string
	StartedAt     time.Time
}

func (v AgentView) Working() bool {
	return v.Status == "queued" || v.Status == "starting" || v.Status == "running"
}

// TeamUpdate replaces every known agent when Reset is set, otherwise it updates the listed ones.
type TeamUpdate struct {
	Reset  bool
	Agents []AgentView
}

// WatchTeam streams team updates to fn until ctx ends, resubscribing after transient failures.
func (m *Member) WatchTeam(ctx context.Context, fn func(TeamUpdate)) {
	attempt := 0
	for ctx.Err() == nil {
		request := connect.NewRequest(&v1.SubscribeRequest{Caller: m.caller, Team: true})
		if m.token != "" {
			request.Header().Set(kernel.RootTokenHeader, m.token)
		}
		stream, err := m.rpc.Subscribe(ctx, request)
		if err == nil {
			for stream.Receive() {
				// Receiving a message resets the backoff for the next failure.
				attempt = 0
				msg := stream.Msg()
				switch {
				case msg.GetResync() != nil:
					fn(TeamUpdate{Reset: true, Agents: views(msg.GetResync().GetAgents())})
				case msg.GetAgentChanged() != nil:
					fn(TeamUpdate{Agents: views([]*v1.AgentView{msg.GetAgentChanged().GetAgent()})})
				}
			}
			err = stream.Err()
			_ = stream.Close()
		}
		if ctx.Err() != nil {
			return
		}
		// Only connection failures back off exponentially; a clean end or an
		// application error retries at the minimum delay.
		if connect.CodeOf(err) == connect.CodeUnavailable {
			attempt++
		} else {
			attempt = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay(attempt)):
		}
	}
}

func views(agents []*v1.AgentView) []AgentView {
	out := make([]AgentView, 0, len(agents))
	for _, view := range agents {
		usage := view.GetUsage()
		out = append(out, AgentView{
			ID: view.GetId(), Name: view.GetName(), Parent: view.GetParent(), Status: view.GetStatus(),
			Description: view.GetDescription(), CurrentTool: view.GetCurrentTool(), Turns: view.GetTurns(),
			ToolCalls: view.GetToolCalls(), ContextTokens: view.GetContextTokens(), Depth: view.GetDepth(),
			Session: view.GetSessionFile(), LastError: view.GetLastError(),
			Usage: llm.Usage{
				Input: usage.GetInput(), Output: usage.GetOutput(), CacheRead: usage.GetCacheRead(), CacheWrite: usage.GetCacheWrite(),
			},
			StartedAt: time.UnixMilli(view.GetStartedAtMs()),
		})
	}
	return out
}
