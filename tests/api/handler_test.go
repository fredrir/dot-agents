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
	client dotagentsv1connect.KernelServiceClient
	fake   *fakes.Runtime
	root   *v1.Caller
}

func setup(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	fake := fakes.NewRuntime()
	k := kernel.New(kernel.Options{
		Team: "team", Cwd: dir, Socket: filepath.Join(dir, "k.sock"), Store: db, Layout: paths.Layout{Home: dir},
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return fake },
	})
	require.NoError(t, k.Start(ctx))
	t.Cleanup(func() { k.Shutdown(ctx) })
	mux := http.NewServeMux()
	mux.Handle(dotagentsv1connect.NewKernelServiceHandler(api.NewHandler(k, func() {})))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := dotagentsv1connect.NewKernelServiceClient(server.Client(), server.URL)
	attached, err := client.Attach(ctx, connect.NewRequest(&v1.AttachRequest{
		Cwd: dir, Model: "m", Thinking: "max",
		Root: &v1.RootAttach{SettingsJson: `{}`, Launcher: &v1.Launcher{Command: "pi"}},
	}))
	require.NoError(t, err)
	return fixture{client: client, fake: fake, root: attached.Msg.GetCaller()}
}

func (f fixture) call(t *testing.T, caller *v1.Caller, name, args string) *v1.CallToolResponse {
	t.Helper()
	response, err := f.client.CallTool(context.Background(), connect.NewRequest(&v1.CallToolRequest{
		Caller: caller, ToolCallId: "call", Name: name, ArgumentsJson: args,
	}))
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
	require.Len(t, member.Msg.GetTools(), 13)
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

	answered := f.call(t, attached.Msg.GetCaller(), "answer_dialog", `{"dialog_id":1,"confirmed":true}`)
	require.False(t, answered.GetIsError(), answered.GetText())
	require.True(t, *child.Answer(t).Answer.Confirmed)
}

func TestStaleLeaseIsFailedPrecondition(t *testing.T) {
	f := setup(t)
	stale := &v1.Caller{AgentId: f.root.GetAgentId(), LeaseEpoch: f.root.GetLeaseEpoch() + 1}
	_, err := f.client.CallTool(context.Background(), connect.NewRequest(&v1.CallToolRequest{
		Caller: stale, Name: "list_agents", ArgumentsJson: `{}`,
	}))
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	require.Equal(t, connect.CodeFailedPrecondition, connectErr.Code())
	require.True(t, strings.HasPrefix(connectErr.Message(), "STALE_LEASE: "))
}
