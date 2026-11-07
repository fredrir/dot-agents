package client

import (
	"context"
	"encoding/json"
	"fmt"

	"connectrpc.com/connect"

	"github.com/fredrir/dot-agents/internal/agent"
	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tools"
)

// Member is one attached agent's view of the kernel; it implements agent.Host.
type Member struct {
	rpc    RPC
	caller *v1.Caller
	inbox  *watch
	token  string
}

func withToken[T any](m *Member, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if m.token != "" {
		req.Header().Set(kernel.RootTokenHeader, m.token)
	}
	return req
}

var _ agent.Host = (*Member)(nil)

func (m *Member) AgentID() string { return m.caller.GetAgentId() }

func (m *Member) CallTool(ctx context.Context, call agent.ToolCall) (tools.Result, error) {
	response, err := m.rpc.CallTool(ctx, withToken(m, &v1.CallToolRequest{
		Caller: m.caller, ToolCallId: call.ID, Name: call.Name, ArgumentsJson: string(call.Arguments),
		ForkSessionFile: call.ForkSession, Model: call.Model, Thinking: call.Thinking,
	}))
	if err != nil {
		return tools.Result{}, wrap(err)
	}
	return tools.Result{Text: response.Msg.GetText(), IsError: response.Msg.GetIsError()}, nil
}

func (m *Member) WaitInbox(ctx context.Context) error {
	return m.inbox.wait(ctx, func(ctx context.Context) (*connect.ServerStreamForClient[v1.SubscribeResponse], error) {
		return m.rpc.Subscribe(ctx, withToken(m, &v1.SubscribeRequest{Caller: m.caller}))
	})
}

func (m *Member) PullInbox(ctx context.Context) ([]agent.InboxMessage, error) {
	response, err := m.rpc.PullInbox(ctx, withToken(m, &v1.PullInboxRequest{Caller: m.caller}))
	if err != nil {
		return nil, wrap(err)
	}
	messages := make([]agent.InboxMessage, 0, len(response.Msg.GetMessages()))
	for _, message := range response.Msg.GetMessages() {
		messages = append(messages, agent.InboxMessage{
			Seq: message.GetSeq(), Kind: message.GetKind(), Sender: message.GetSender(), Parts: message.GetParts(),
		})
	}
	return messages, nil
}

func (m *Member) AckInbox(ctx context.Context, seqs []int64) error {
	_, err := m.rpc.AckInbox(ctx, withToken(m, &v1.AckInboxRequest{Caller: m.caller, Seqs: seqs}))
	return wrap(err)
}

func (m *Member) ReadTranscript(ctx context.Context, session string) ([]llm.Message, error) {
	entries, err := m.Transcript(ctx, session, 0)
	if err != nil {
		return nil, err
	}
	messages := make([]llm.Message, 0, len(entries))
	for _, entry := range entries {
		messages = append(messages, entry.Message)
	}
	return messages, nil
}

type Entry struct {
	Seq     int64
	Message llm.Message
}

// Transcript reads any session in the team after seq, for incremental viewers.
func (m *Member) Transcript(ctx context.Context, session string, after int64) ([]Entry, error) {
	if session == "" {
		return nil, nil
	}
	response, err := m.rpc.ReadTranscript(ctx, withToken(m, &v1.ReadTranscriptRequest{
		Caller: m.caller, Session: session, AfterSeq: after,
	}))
	if err != nil {
		return nil, wrap(err)
	}
	entries := make([]Entry, 0, len(response.Msg.GetEntries()))
	for _, raw := range response.Msg.GetEntries() {
		var message llm.Message
		if err := json.Unmarshal([]byte(raw.GetMessageJson()), &message); err != nil {
			return nil, fmt.Errorf("decode transcript %d: %w", raw.GetSeq(), err)
		}
		entries = append(entries, Entry{Seq: raw.GetSeq(), Message: message})
	}
	return entries, nil
}

func (m *Member) AppendTranscript(ctx context.Context, session string, messages ...llm.Message) error {
	if len(messages) == 0 {
		return nil
	}
	encoded := make([]string, 0, len(messages))
	for _, message := range messages {
		raw, err := json.Marshal(message)
		if err != nil {
			return fmt.Errorf("encode message: %w", err)
		}
		encoded = append(encoded, string(raw))
	}
	_, err := m.rpc.AppendTranscript(ctx, withToken(m, &v1.AppendTranscriptRequest{
		Caller: m.caller, Session: session, MessagesJson: encoded,
	}))
	return wrap(err)
}

func (m *Member) RecordRequest(ctx context.Context, payload []byte, files []agent.ContextFile) error {
	contextFiles := make([]*v1.ContextFile, 0, len(files))
	for _, file := range files {
		contextFiles = append(contextFiles, &v1.ContextFile{Path: file.Path, Chars: file.Chars})
	}
	_, err := m.rpc.RecordRequest(ctx, withToken(m, &v1.RecordRequestRequest{
		Caller: m.caller, PayloadJson: string(payload), ContextFiles: contextFiles,
	}))
	return wrap(err)
}

func (m *Member) RecordUsage(ctx context.Context, usage llm.Usage, contextTokens int64) error {
	_, err := m.rpc.RecordUsage(ctx, withToken(m, &v1.RecordUsageRequest{
		Caller: m.caller,
		Usage: &v1.Usage{
			Input: usage.Input, Output: usage.Output, CacheRead: usage.CacheRead, CacheWrite: usage.CacheWrite,
			Total: usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite,
		},
		ContextTokens: contextTokens,
	}))
	return wrap(err)
}

// RecordCompaction journals a native compaction and returns the identity/pin
// marker the agent prepends to its summary, matching the bridge's behavior.
func (m *Member) RecordCompaction(ctx context.Context, tokensBefore int64, summary, firstKeptEntryID string) (string, error) {
	response, err := m.rpc.RecordCompaction(ctx, withToken(m, &v1.RecordCompactionRequest{
		Caller: m.caller, TokensBefore: tokensBefore, Summary: summary, FirstKeptEntryId: firstKeptEntryID,
	}))
	if err != nil {
		return "", wrap(err)
	}
	return response.Msg.GetMarker(), nil
}

func (m *Member) ReportActivity(ctx context.Context, running bool) error {
	_, err := m.rpc.ReportActivity(ctx, withToken(m, &v1.ReportActivityRequest{Caller: m.caller, Running: running}))
	return wrap(err)
}

func (m *Member) SendUserMessage(ctx context.Context, agentName, text string) error {
	_, err := m.rpc.SendUserMessage(ctx, withToken(m, &v1.SendUserMessageRequest{
		Caller: m.caller, Agent: agentName, Text: text,
	}))
	return wrap(err)
}

func (m *Member) Interrupt(ctx context.Context, agentName string) error {
	_, err := m.rpc.Interrupt(ctx, withToken(m, &v1.InterruptRequest{Caller: m.caller, Agent: agentName}))
	return wrap(err)
}
