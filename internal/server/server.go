// Package server offers the kernel to the pi extension over a Unix socket.
package server

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"

	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
	"github.com/fredrir/dot-agents/internal/gen/dotagents/v1/dotagentsv1connect"
	"github.com/fredrir/dot-agents/internal/kernel"
)

type service struct{ kernel *kernel.Kernel }

func Handler(k *kernel.Kernel) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(dotagentsv1connect.NewKernelServiceHandler(service{k}))
	return mux
}

func (s service) Attach(_ context.Context, req *connect.Request[v1.AttachRequest]) (*connect.Response[v1.AttachResponse], error) {
	tools, err := s.kernel.Tools(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, err)
	}
	response := &v1.AttachResponse{SessionDir: s.kernel.SessionDir()}
	for _, tool := range tools {
		response.Tools = append(response.Tools, &v1.Tool{
			Name: tool.Name, Label: tool.Label, Description: tool.Description, ParametersJson: string(tool.Parameters),
		})
	}
	return connect.NewResponse(response), nil
}

func (s service) Events(ctx context.Context, req *connect.Request[v1.EventsRequest], stream *connect.ServerStream[v1.EventsResponse]) error {
	if req.Msg.GetAgentId() != s.kernel.LeadID() {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only the lead receives events"))
	}
	return s.kernel.Follow(ctx, func(update kernel.Update) error {
		response := &v1.EventsResponse{Messages: update.Messages}
		for _, worker := range update.Workers {
			response.Workers = append(response.Workers, &v1.Worker{
				Name: worker.Name, Status: string(worker.Status), Tool: worker.Tool, Turns: int32(worker.Turns),
				InputTokens: worker.InputTokens, OutputTokens: worker.OutputTokens,
			})
		}
		return stream.Send(response)
	})
}

// CallTool reports a failed tool as a result, because the model should see it.
func (s service) CallTool(ctx context.Context, req *connect.Request[v1.CallToolRequest]) (*connect.Response[v1.CallToolResponse], error) {
	text, err := s.kernel.CallTool(ctx, req.Msg.GetAgentId(), kernel.Call{
		Tool: req.Msg.GetName(), Arguments: []byte(req.Msg.GetArgumentsJson()),
		Model: req.Msg.GetModel(), Thinking: req.Msg.GetThinking(), ForkSessionFile: req.Msg.GetForkSessionFile(),
	})
	response := &v1.CallToolResponse{Text: text}
	if err != nil {
		response = &v1.CallToolResponse{Text: err.Error(), IsError: true}
	}
	return connect.NewResponse(response), nil
}

func (s service) Wake(_ context.Context, req *connect.Request[v1.WakeRequest]) (*connect.Response[v1.WakeResponse], error) {
	if err := s.kernel.Wake(req.Msg.GetAgentId()); err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, err)
	}
	return connect.NewResponse(&v1.WakeResponse{}), nil
}

func (s service) SetBusy(_ context.Context, req *connect.Request[v1.SetBusyRequest]) (*connect.Response[v1.SetBusyResponse], error) {
	if req.Msg.GetAgentId() != s.kernel.LeadID() {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the lead reports this"))
	}
	s.kernel.SetLeadBusy(req.Msg.GetBusy())
	return connect.NewResponse(&v1.SetBusyResponse{}), nil
}
