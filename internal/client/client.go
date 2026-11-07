package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"

	"connectrpc.com/connect"

	"github.com/fredrir/dot-agents/internal/agent"
	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
	"github.com/fredrir/dot-agents/internal/gen/dotagents/v1/dotagentsv1connect"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/llm"
)

type RPC = dotagentsv1connect.KernelServiceClient

func Dial(socket string) RPC {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		},
	}
	return dotagentsv1connect.NewKernelServiceClient(&http.Client{Transport: transport}, "http://dot-agents")
}

type Route struct {
	SessionFile string
	SessionID   string
	Cwd         string
	Model       string
	Thinking    string
}

type Root struct {
	Route
	// Token must match the kernel's root token. It travels in a request header
	// so the attach payload never carries the secret.
	Token string
}

type Caller struct {
	AgentID string
	Epoch   int64
}

func AttachRoot(ctx context.Context, rpc RPC, root Root) (*Member, agent.Attachment, []string, error) {
	request := connect.NewRequest(&v1.AttachRequest{
		SessionFile: root.SessionFile, SessionId: root.SessionID, Cwd: root.Cwd, Model: root.Model, Thinking: root.Thinking,
		Root: &v1.RootAttach{},
	})
	request.Header().Set(kernel.RootTokenHeader, root.Token)
	response, err := rpc.Attach(ctx, request)
	if err != nil {
		return nil, agent.Attachment{}, nil, wrap(err)
	}
	member, attachment := attached(rpc, response.Msg)
	member.token = root.Token
	return member, attachment, response.Msg.GetWarnings(), nil
}

func AttachMember(ctx context.Context, rpc RPC, caller Caller, route Route) (*Member, agent.Attachment, error) {
	response, err := rpc.Attach(ctx, connect.NewRequest(&v1.AttachRequest{
		Caller:      &v1.Caller{AgentId: caller.AgentID, LeaseEpoch: caller.Epoch},
		SessionFile: route.SessionFile, SessionId: route.SessionID, Cwd: route.Cwd, Model: route.Model, Thinking: route.Thinking,
	}))
	if err != nil {
		return nil, agent.Attachment{}, wrap(err)
	}
	member, attachment := attached(rpc, response.Msg)
	return member, attachment, nil
}

func attached(rpc RPC, msg *v1.AttachResponse) (*Member, agent.Attachment) {
	kernelTools := make([]agent.KernelTool, 0, len(msg.GetTools()))
	for _, tool := range msg.GetTools() {
		kernelTools = append(kernelTools, agent.KernelTool{
			Spec: llm.ToolSpec{
				Name: tool.GetName(), Description: tool.GetDescription(), Parameters: json.RawMessage(tool.GetParametersJson()),
			},
			ForkSnapshot: tool.GetForkSnapshot(),
		})
	}
	member := &Member{rpc: rpc, caller: msg.GetCaller(), inbox: newWatch()}
	return member, agent.Attachment{
		Name: msg.GetName(), Tools: kernelTools, SystemPrompt: msg.GetSystemPrompt(), Identity: msg.GetIdentity(),
	}
}

// wrap marks fenced leases as lost so agents stop instead of retrying.
func wrap(err error) error {
	if err == nil {
		return nil
	}
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return fmt.Errorf("%w: %w", agent.ErrLost, err)
	}
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		return errors.New(connectErr.Message())
	}
	return err
}
