package api

import (
	"context"
	"encoding/json"

	"connectrpc.com/connect"

	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
)

func (h *Handler) AppendTranscript(ctx context.Context, req *connect.Request[v1.AppendTranscriptRequest]) (*connect.Response[v1.AppendTranscriptResponse], error) {
	messages := make([]json.RawMessage, 0, len(req.Msg.GetMessagesJson()))
	for _, message := range req.Msg.GetMessagesJson() {
		messages = append(messages, json.RawMessage(message))
	}
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	last, err := h.kernel.AppendTranscript(ctx, who, req.Msg.GetSession(), messages)
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&v1.AppendTranscriptResponse{LastSeq: last}), nil
}

func (h *Handler) ReadTranscript(ctx context.Context, req *connect.Request[v1.ReadTranscriptRequest]) (*connect.Response[v1.ReadTranscriptResponse], error) {
	who, err := h.authenticatedCaller(req.Header(), req.Msg.GetCaller())
	if err != nil {
		return nil, toConnect(err)
	}
	entries, err := h.kernel.ReadTranscript(ctx, who, req.Msg.GetSession(), req.Msg.GetAfterSeq())
	if err != nil {
		return nil, toConnect(err)
	}
	out := make([]*v1.TranscriptEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, &v1.TranscriptEntry{Seq: entry.Seq, MessageJson: string(entry.Message)})
	}
	return connect.NewResponse(&v1.ReadTranscriptResponse{Entries: out}), nil
}
