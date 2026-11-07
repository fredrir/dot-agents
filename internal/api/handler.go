package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"connectrpc.com/connect"

	"github.com/fredrir/dot-agents/internal/bus"
	"github.com/fredrir/dot-agents/internal/domain"
	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
	"github.com/fredrir/dot-agents/internal/gen/dotagents/v1/dotagentsv1connect"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/receipt"
)

type Handler struct {
	dotagentsv1connect.UnimplementedKernelServiceHandler
	kernel   *kernel.Kernel
	subs     subscriber
	shutdown func()
}

type subscriber interface {
	Subscribe(filter func(kernel.Event) bool) *bus.Subscription[kernel.Event]
}

func NewHandler(k *kernel.Kernel, shutdown func()) *Handler {
	return &Handler{kernel: k, subs: k, shutdown: shutdown}
}

func jsonText(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode result: %w", err)
	}
	return string(encoded), nil
}

func caller(c *v1.Caller) kernel.Caller {
	return kernel.Caller{AgentID: c.GetAgentId(), Epoch: c.GetLeaseEpoch(), DialogID: c.GetDialogId()}
}

// authenticatedCaller resolves the claimed lease. A caller that claims the root
// agent must also present the root token: the id and epoch are observable and
// guessable, the token is not. Every RPC that takes a Caller goes through this
// check, so a member cannot act as root even with a forged caller.
func (h *Handler) authenticatedCaller(header http.Header, c *v1.Caller) (kernel.Caller, error) {
	who := caller(c)
	if h.kernel.IsRootAgent(who.AgentID) && h.rootAuthenticated(header) != nil {
		return kernel.Caller{}, domain.Errorf(domain.CodeUnauthorized, "root calls require the root token")
	}
	return who, nil
}

func toConnect(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return connect.NewError(connect.CodeCanceled, err)
	}
	code := domain.CodeOf(err)
	message := err.Error()
	if code != "" {
		message = fmt.Sprintf("%s: %s", code, err.Error())
	}
	switch code {
	case "":
		return connect.NewError(connect.CodeInternal, err)
	case domain.CodeNotFound, domain.CodeTaskNotFound, domain.CodeMemberNotFound:
		return connect.NewError(connect.CodeNotFound, errors.New(message))
	case domain.CodeStaleLease, domain.CodeFenced:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(message))
	case domain.CodeUnavailable:
		return connect.NewError(connect.CodeUnavailable, errors.New(message))
	default:
		return connect.NewError(connect.CodeInvalidArgument, errors.New(message))
	}
}

func (h *Handler) Attach(ctx context.Context, req *connect.Request[v1.AttachRequest]) (*connect.Response[v1.AttachResponse], error) {
	msg := req.Msg
	who, err := h.authenticatedCaller(req.Header(), msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	request := kernel.AttachRequest{
		Caller: who, SessionFile: msg.GetSessionFile(), SessionID: msg.GetSessionId(),
		Cwd: msg.GetCwd(), Model: msg.GetModel(), Thinking: msg.GetThinking(),
		Root:      msg.GetRoot() != nil,
		RootToken: req.Header().Get(kernel.RootTokenHeader),
	}
	// Root settings, bridge and launcher fields in the proto are legacy and
	// intentionally ignored: trusted configuration comes from Kernel.Options.
	result, err := h.kernel.Attach(ctx, request)
	if err != nil {
		return nil, toConnect(err)
	}
	tools := make([]*v1.ToolDefinition, 0, len(result.Tools))
	for _, tool := range result.Tools {
		tools = append(tools, &v1.ToolDefinition{
			Name: tool.Name, Label: tool.Label, Description: tool.Description,
			ParametersJson: string(tool.Parameters), OutputSchemaJson: string(tool.Output), ForkSnapshot: tool.ForkSnapshot,
		})
	}
	return connect.NewResponse(&v1.AttachResponse{
		Caller:       &v1.Caller{AgentId: result.Caller.AgentID, LeaseEpoch: result.Caller.Epoch, DialogId: result.Caller.DialogID},
		Name:         result.Name,
		Tools:        tools,
		SystemPrompt: result.SystemPrompt,
		Identity:     result.Identity,
		Warnings:     result.Warnings,
		SessionDir:   result.SessionDir,
	}), nil
}

func (h *Handler) Subscribe(ctx context.Context, req *connect.Request[v1.SubscribeRequest], stream *connect.ServerStream[v1.SubscribeResponse]) error {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return toConnect(err)
	}
	// Team-wide events expose every agent id. Only the token-authenticated
	// root may see them, so a member cannot learn an id to impersonate.
	team := req.Msg.GetTeam()
	if team && h.rootAuthenticated(req.Header()) != nil {
		return toConnect(domain.Errorf(domain.CodeUnauthorized, "team events require the root token"))
	}
	sub := h.subs.Subscribe(func(event kernel.Event) bool {
		return event.AgentID == who.AgentID || (team && event.Kind == kernel.EventAgent)
	})
	defer sub.Close()
	if err := h.resync(ctx, stream, team); err != nil {
		return err
	}
	for {
		event, err := sub.Next(ctx)
		switch {
		case errors.Is(err, bus.ErrLagged):
			if err := h.resync(ctx, stream, team); err != nil {
				return err
			}
			continue
		case errors.Is(err, bus.ErrClosed), errors.Is(err, context.Canceled):
			return nil
		case err != nil:
			return toConnect(err)
		}
		if err := stream.Send(eventMessage(event)); err != nil {
			return err
		}
	}
}

func (h *Handler) resync(ctx context.Context, stream *connect.ServerStream[v1.SubscribeResponse], team bool) error {
	resync := &v1.Resync{}
	if team {
		views, err := h.kernel.Snapshot(ctx)
		if err != nil {
			return toConnect(err)
		}
		resync.Agents = agentViews(views)
	}
	return stream.Send(&v1.SubscribeResponse{Kind: &v1.SubscribeResponse_Resync{Resync: resync}})
}

func eventMessage(event kernel.Event) *v1.SubscribeResponse {
	if event.Kind == kernel.EventAgent && event.Agent != nil {
		return &v1.SubscribeResponse{Kind: &v1.SubscribeResponse_AgentChanged{
			AgentChanged: &v1.AgentChanged{Agent: agentView(*event.Agent)},
		}}
	}
	return &v1.SubscribeResponse{Kind: &v1.SubscribeResponse_InboxReady{InboxReady: &v1.InboxReady{}}}
}

func agentViews(views []kernel.AgentView) []*v1.AgentView {
	out := make([]*v1.AgentView, 0, len(views))
	for _, view := range views {
		out = append(out, agentView(view))
	}
	return out
}

func agentView(view kernel.AgentView) *v1.AgentView {
	return &v1.AgentView{
		Id: view.ID, Name: view.Name, Parent: view.Parent, Status: string(view.Status),
		Description: view.Description, CurrentTool: view.CurrentTool, Turns: view.Turns, ToolCalls: view.ToolCalls,
		Usage: &v1.Usage{
			Input: view.Usage.Input, Output: view.Usage.Output, CacheRead: view.Usage.CacheRead, CacheWrite: view.Usage.CacheWrite,
			Total: view.Usage.Input + view.Usage.Output + view.Usage.CacheRead + view.Usage.CacheWrite,
		},
		ContextTokens: view.ContextTokens, StartedAtMs: view.StartedAtMS, UpdatedAtMs: view.UpdatedAtMS,
		LastError: view.LastError, LastStopReason: view.LastStopReason, Depth: view.Depth, SessionFile: view.SessionFile,
	}
}

func (h *Handler) PullInbox(ctx context.Context, req *connect.Request[v1.PullInboxRequest]) (*connect.Response[v1.PullInboxResponse], error) {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	messages, err := h.kernel.PullInbox(ctx, who)
	if err != nil {
		return nil, toConnect(err)
	}
	out := make([]*v1.InboxMessage, 0, len(messages))
	for _, message := range messages {
		out = append(out, &v1.InboxMessage{Seq: message.Seq, Kind: message.Kind, Sender: message.Sender, Parts: message.Parts})
	}
	return connect.NewResponse(&v1.PullInboxResponse{Messages: out}), nil
}

func (h *Handler) AckInbox(ctx context.Context, req *connect.Request[v1.AckInboxRequest]) (*connect.Response[v1.AckInboxResponse], error) {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	if err := h.kernel.AckInbox(ctx, who, req.Msg.GetSeqs()); err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.AckInboxResponse{}), nil
}

func (h *Handler) CallTool(ctx context.Context, req *connect.Request[v1.CallToolRequest]) (*connect.Response[v1.CallToolResponse], error) {
	msg := req.Msg
	who, err := h.authenticatedCaller(req.Header(), msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	result, err := h.kernel.CallTool(ctx, kernel.ToolCall{
		Caller: who, CallID: msg.GetToolCallId(), Name: msg.GetName(),
		Arguments: []byte(msg.GetArgumentsJson()), ForkSessionFile: msg.GetForkSessionFile(),
		Model: msg.GetModel(), Thinking: msg.GetThinking(),
	})
	if err != nil {
		return nil, toConnect(err)
	}
	response := &v1.CallToolResponse{Text: result.Text, IsError: result.IsError}
	if result.Structured != nil {
		encoded, err := jsonText(result.Structured)
		if err != nil {
			return nil, toConnect(err)
		}
		response.StructuredJson = encoded
	}
	return connect.NewResponse(response), nil
}

func (h *Handler) RecordRequest(ctx context.Context, req *connect.Request[v1.RecordRequestRequest]) (*connect.Response[v1.RecordRequestResponse], error) {
	files := make([]receipt.ContextFile, 0, len(req.Msg.GetContextFiles()))
	for _, file := range req.Msg.GetContextFiles() {
		files = append(files, receipt.ContextFile{Path: file.GetPath(), Chars: file.GetChars()})
	}
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	err = h.kernel.RecordRequest(ctx, kernel.RequestRecord{
		Caller: who, Payload: []byte(req.Msg.GetPayloadJson()),
		ContextFiles: files, Skills: req.Msg.GetSkills(),
	})
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.RecordRequestResponse{}), nil
}

func (h *Handler) RecordUsage(ctx context.Context, req *connect.Request[v1.RecordUsageRequest]) (*connect.Response[v1.RecordUsageResponse], error) {
	usage := req.Msg.GetUsage()
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	err = h.kernel.RecordUsage(ctx, kernel.UsageRecord{
		Caller: who,
		Usage: kernel.Usage{
			Input: usage.GetInput(), Output: usage.GetOutput(), CacheRead: usage.GetCacheRead(), CacheWrite: usage.GetCacheWrite(),
		},
		ContextTokens: req.Msg.GetContextTokens(),
	})
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.RecordUsageResponse{}), nil
}

func (h *Handler) RecordCompaction(ctx context.Context, req *connect.Request[v1.RecordCompactionRequest]) (*connect.Response[v1.RecordCompactionResponse], error) {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	marker, err := h.kernel.RecordCompaction(ctx, kernel.CompactionRecord{
		Caller: who, TokensBefore: req.Msg.GetTokensBefore(),
		Summary: req.Msg.GetSummary(), FirstKeptEntryID: req.Msg.GetFirstKeptEntryId(),
	})
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.RecordCompactionResponse{Marker: marker}), nil
}

func (h *Handler) ReportActivity(ctx context.Context, req *connect.Request[v1.ReportActivityRequest]) (*connect.Response[v1.ReportActivityResponse], error) {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	if err := h.kernel.ReportActivity(ctx, who, req.Msg.GetRunning()); err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.ReportActivityResponse{}), nil
}

func (h *Handler) Snapshot(ctx context.Context, req *connect.Request[v1.SnapshotRequest]) (*connect.Response[v1.SnapshotResponse], error) {
	views, err := h.kernel.Snapshot(ctx)
	if err != nil {
		return nil, toConnect(err)
	}
	// Agent ids are lease identifiers. Only the root may learn them; members
	// address each other by name, so a redacted view is still useful.
	if h.rootAuthenticated(req.Header()) != nil {
		for i := range views {
			views[i].ID = ""
		}
	}
	return connect.NewResponse(&v1.SnapshotResponse{Agents: agentViews(views)}), nil
}

// rootAuthenticated reports whether the request carries the kernel's root
// token. The token is the only proof of root that does not depend on state a
// member could observe.
func (h *Handler) rootAuthenticated(header http.Header) error {
	return h.kernel.AuthorizeRootToken(header.Get(kernel.RootTokenHeader))
}

func (h *Handler) SendUserMessage(ctx context.Context, req *connect.Request[v1.SendUserMessageRequest]) (*connect.Response[v1.SendUserMessageResponse], error) {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	if err := h.kernel.SendUserMessage(ctx, who, req.Msg.GetAgent(), req.Msg.GetText()); err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.SendUserMessageResponse{}), nil
}

func (h *Handler) Interrupt(ctx context.Context, req *connect.Request[v1.InterruptRequest]) (*connect.Response[v1.InterruptResponse], error) {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	if err := h.kernel.Interrupt(ctx, who, req.Msg.GetAgent()); err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.InterruptResponse{}), nil
}

func (h *Handler) Shutdown(ctx context.Context, req *connect.Request[v1.ShutdownRequest]) (*connect.Response[v1.ShutdownResponse], error) {
	if err := h.kernel.AuthorizeRoot(ctx, caller(req.Msg.GetCaller()), req.Header().Get(kernel.RootTokenHeader)); err != nil {
		return nil, toConnect(err)
	}
	go h.shutdown()
	return connect.NewResponse(&v1.ShutdownResponse{}), nil
}
