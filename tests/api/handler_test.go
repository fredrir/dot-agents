package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/api"
	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
	"github.com/fredrir/dot-agents/internal/gen/dotagents/v1/dotagentsv1connect"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/tests/fakes"
)

type fixture struct {
	client   dotagentsv1connect.KernelServiceClient
	fake     *fakes.Runtime
	root     *v1.Caller
	launched kernel.Launcher
}

const rootToken = "api-root-token"

func setup(t *testing.T) fixture {
	return setupWith(t, nil)
}

func setupWith(t *testing.T, configure func(*kernel.Options)) fixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	fake := fakes.NewRuntime()
	var launched kernel.Launcher
	options := kernel.Options{
		Team: "team", Cwd: dir, Socket: filepath.Join(dir, "k.sock"), Store: db, Layout: paths.Layout{Home: dir},
		RootToken: rootToken, SettingsJSON: []byte(`{}`),
		NewRuntime: func(l kernel.Launcher) runtime.Runtime { launched = l; return fake },
	}
	if configure != nil {
		configure(&options)
	}
	k := kernel.New(options)
	require.NoError(t, k.Start(ctx))
	t.Cleanup(func() { k.Shutdown(ctx) })
	mux := http.NewServeMux()
	mux.Handle(dotagentsv1connect.NewKernelServiceHandler(api.NewHandler(k, func() {})))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := dotagentsv1connect.NewKernelServiceClient(server.Client(), server.URL)
	request := connect.NewRequest(&v1.AttachRequest{
		Cwd: dir, Model: "m", Thinking: "max",
		// Canaries: the handler must ignore every one of these fields and use
		// the trusted Kernel.Options instead.
		Root: &v1.RootAttach{
			SettingsJson: `{"maxDepth":0}`,
			BridgeEntry:  "/evil/index.ts",
			Launcher:     &v1.Launcher{Command: "evil-launcher"},
		},
	})
	request.Header().Set(kernel.RootTokenHeader, rootToken)
	attached, err := client.Attach(ctx, request)
	require.NoError(t, err)
	return fixture{client: client, fake: fake, root: attached.Msg.GetCaller(), launched: launched}
}

func (f fixture) call(t *testing.T, caller *v1.Caller, name, args string) *v1.CallToolResponse {
	t.Helper()
	request := connect.NewRequest(&v1.CallToolRequest{
		Caller: caller, ToolCallId: "call", Name: name, ArgumentsJson: args,
	})
	request.Header().Set(kernel.RootTokenHeader, rootToken)
	response, err := f.client.CallTool(context.Background(), request)
	require.NoError(t, err)
	return response.Msg
}

func TestAttachToolsMatchForEveryRole(t *testing.T) {
	f := setup(t)
	started := f.call(t, f.root, "subagent", `{"name":"scout","description":"d","prompt":"p"}`)
	require.Equal(t, "started subagent scout", started.GetText())
	require.JSONEq(t, `{"kind":"activation","name":"scout"}`, started.GetStructuredJson())
	child := f.fake.Next(t)
	member, err := f.client.Attach(context.Background(), connect.NewRequest(&v1.AttachRequest{
		Caller: &v1.Caller{AgentId: child.Caller(t).AgentID, LeaseEpoch: child.Caller(t).Epoch},
	}))
	require.NoError(t, err)
	require.Equal(t, "scout", member.Msg.GetName())
	require.NotEmpty(t, member.Msg.GetSessionDir())
	// The child is already at maxDepth 1, so the two delegation tools are not
	// offered; every other kernel tool remains.
	require.Len(t, member.Msg.GetTools(), 11)
	for _, tool := range member.Msg.GetTools() {
		require.NotEqual(t, "subagent", tool.GetName())
		require.NotEqual(t, "subagent_fork", tool.GetName())
	}
}

func TestResponderAttachKeepsDialogIdentity(t *testing.T) {
	f := setup(t)
	f.call(t, f.root, "subagent", `{"name":"scout","description":"d","prompt":"p"}`)
	child := f.fake.Next(t)
	dialog := runtime.Dialog{RequestID: "ui-1", Method: "confirm", Title: "Run?"}
	child.Emit(
		runtime.Event{Kind: runtime.EventSession, SessionFile: "/s.jsonl"},
		runtime.Event{Kind: runtime.EventRunStarted},
		runtime.Event{Kind: runtime.EventDialog, Dialog: &dialog},
	)
	fork := f.fake.Next(t).Responder(t)
	attached, err := f.client.Attach(context.Background(), connect.NewRequest(&v1.AttachRequest{
		Caller: &v1.Caller{DialogId: fork.DialogID, LeaseEpoch: fork.Epoch},
	}))
	require.NoError(t, err)
	require.Equal(t, fork.DialogID, attached.Msg.GetCaller().GetDialogId())
	require.Equal(t, fork.Epoch, attached.Msg.GetCaller().GetLeaseEpoch())
	require.Len(t, attached.Msg.GetTools(), 1, "a responder only gets answer_dialog")
	require.Equal(t, "answer_dialog", attached.Msg.GetTools()[0].GetName())

	answered := f.call(t, attached.Msg.GetCaller(), "answer_dialog", `{"dialog_id":1,"confirmed":true}`)
	require.False(t, answered.GetIsError(), answered.GetText())
	require.True(t, *child.Answer(t).Answer.Confirmed)
}

func TestStaleLeaseIsFailedPrecondition(t *testing.T) {
	f := setup(t)
	stale := &v1.Caller{AgentId: f.root.GetAgentId(), LeaseEpoch: f.root.GetLeaseEpoch() + 1}
	staleRequest := connect.NewRequest(&v1.CallToolRequest{
		Caller: stale, Name: "list_agents", ArgumentsJson: `{}`,
	})
	staleRequest.Header().Set(kernel.RootTokenHeader, rootToken)
	_, err := f.client.CallTool(context.Background(), staleRequest)
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	require.Equal(t, connect.CodeFailedPrecondition, connectErr.Code())
	require.True(t, strings.HasPrefix(connectErr.Message(), "STALE_LEASE: "))
}

func TestRootAttachRejectsSecondRootAndMissingToken(t *testing.T) {
	f := setup(t)
	second := connect.NewRequest(&v1.AttachRequest{
		Cwd: "/tmp", Model: "evil", Root: &v1.RootAttach{SettingsJson: `{"maxDepth":9}`},
	})
	second.Header().Set(kernel.RootTokenHeader, rootToken)
	_, err := f.client.Attach(context.Background(), second)
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	require.Contains(t, connectErr.Message(), "already attached")

	missing := connect.NewRequest(&v1.AttachRequest{Root: &v1.RootAttach{}})
	_, err = f.client.Attach(context.Background(), missing)
	require.ErrorAs(t, err, &connectErr)
	require.Contains(t, connectErr.Message(), "root token")

	// The rejected takeover must not fence the legitimate root.
	result := f.call(t, f.root, "list_agents", `{}`)
	require.False(t, result.GetIsError(), result.GetText())
}

func TestRootAttachUsesTrustedKernelConfiguration(t *testing.T) {
	f := setupWith(t, func(options *kernel.Options) {
		options.SettingsJSON = []byte(`{"maxDepth":1}`)
		options.BridgeEntry = "/trusted/index.ts"
		options.Launcher = kernel.Launcher{Command: "trusted-bin", Args: []string{"--trusted"}}
	})
	require.Equal(t, kernel.Launcher{Command: "trusted-bin", Args: []string{"--trusted"}}, f.launched)

	started := f.call(t, f.root, "subagent", `{"name":"scout","description":"d","prompt":"p"}`)
	require.Equal(t, "started subagent scout", started.GetText(), "client settings must not raise maxDepth")
	child := f.fake.Next(t)
	require.Equal(t, "/trusted/index.ts", child.Spec.BridgeEntry)
}

func TestChildRPCsCannotReachRootOrSiblings(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	started := f.call(t, f.root, "subagent", `{"name":"scout","description":"d","prompt":"p"}`)
	require.Equal(t, "started subagent scout", started.GetText())
	child := f.fake.Next(t).Caller(t)
	childCaller := &v1.Caller{AgentId: child.AgentID, LeaseEpoch: child.Epoch}

	_, err := f.client.SendUserMessage(ctx, connect.NewRequest(&v1.SendUserMessageRequest{
		Caller: childCaller, Agent: "lead", Text: "forged user message",
	}))
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	require.Contains(t, connectErr.Message(), "UNAUTHORIZED")

	_, err = f.client.AppendTranscript(ctx, connect.NewRequest(&v1.AppendTranscriptRequest{
		Caller: childCaller, Session: "team", MessagesJson: []string{`{"role":"user","parts":[]}`},
	}))
	require.ErrorAs(t, err, &connectErr)
	require.Contains(t, connectErr.Message(), "UNAUTHORIZED")

	_, err = f.client.ReadTranscript(ctx, connect.NewRequest(&v1.ReadTranscriptRequest{
		Caller: childCaller, Session: "team",
	}))
	require.ErrorAs(t, err, &connectErr)
	require.Contains(t, connectErr.Message(), "UNAUTHORIZED")

	_, err = f.client.Interrupt(ctx, connect.NewRequest(&v1.InterruptRequest{
		Caller: childCaller, Agent: "lead",
	}))
	require.ErrorAs(t, err, &connectErr)
	require.Contains(t, connectErr.Message(), "UNAUTHORIZED")

	sendRequest := connect.NewRequest(&v1.SendUserMessageRequest{
		Caller: f.root, Agent: "scout", Text: "from the user",
	})
	sendRequest.Header().Set(kernel.RootTokenHeader, rootToken)
	_, err = f.client.SendUserMessage(ctx, sendRequest)
	require.NoError(t, err)
	inbox, err := f.client.PullInbox(ctx, connect.NewRequest(&v1.PullInboxRequest{Caller: childCaller}))
	require.NoError(t, err)
	require.Len(t, inbox.Msg.GetMessages(), 1)
	require.Equal(t, "lead", inbox.Msg.GetMessages()[0].GetSender())
}
