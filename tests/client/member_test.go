package client_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/api"
	"github.com/fredrir/dot-agents/internal/client"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/paths"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/tests/fakes"
)

// serve runs a kernel behind a real unix socket; macOS caps socket paths, so it lives under /tmp.
func serve(t *testing.T) *client.Member {
	return serveWithToken(t, "client-root-token")
}

func serveWithToken(t *testing.T, token string) *client.Member {
	t.Helper()
	ctx := context.Background()
	dir, err := os.MkdirTemp("/tmp", "da-client-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	db, err := store.Open(ctx, filepath.Join(dir, "state.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	socket := filepath.Join(dir, "k.sock")
	k := kernel.New(kernel.Options{
		Team: "team", Cwd: dir, Socket: socket, Store: db, Layout: paths.Layout{Home: dir},
		RootToken: token, SettingsJSON: []byte(`{}`),
		NewRuntime: func(kernel.Launcher) runtime.Runtime { return fakes.NewRuntime() },
	})
	require.NoError(t, k.Start(ctx))
	server, err := api.Listen(socket, api.NewHandler(k, func() {}))
	require.NoError(t, err)
	go func() { _ = server.Serve() }()
	t.Cleanup(func() {
		k.Shutdown(ctx)
		_ = server.Close(ctx)
	})
	member, attachment, _, err := client.AttachRoot(ctx, client.Dial(socket), client.Root{
		Route: client.Route{SessionFile: "team", Cwd: dir}, Token: token,
	})
	require.NoError(t, err)
	require.Equal(t, "lead", attachment.Name)
	require.NotEmpty(t, attachment.Tools)
	return member
}

func TestTranscriptRoundTripsMessages(t *testing.T) {
	member := serve(t)
	ctx := context.Background()
	sent := []llm.Message{
		llm.UserText(llm.OriginTyped, "", "hi"),
		{Role: llm.RoleAssistant, Model: "p/m", Usage: &llm.Usage{Input: 3}, Parts: []llm.Part{{Kind: llm.PartText, Text: "hello"}}},
	}
	require.NoError(t, member.AppendTranscript(ctx, "team", sent...))
	got, err := member.ReadTranscript(ctx, "team")
	require.NoError(t, err)
	require.Equal(t, sent, got)
	tail, err := member.Transcript(ctx, "team", 1)
	require.NoError(t, err)
	require.Len(t, tail, 1)
	require.Equal(t, "hello", tail[0].Message.Text())
}

func TestWaitInboxWakesForUserMessages(t *testing.T) {
	member := serve(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, member.WaitInbox(ctx), "subscribing wakes once to drain what is pending")
	require.NoError(t, member.SendUserMessage(ctx, "lead", "ping"))
	require.NoError(t, member.WaitInbox(ctx))
	messages, err := member.PullInbox(ctx)
	require.NoError(t, err)
	require.Len(t, messages, 1)
	require.Equal(t, []string{"ping"}, messages[0].Parts)
	require.NoError(t, member.AckInbox(ctx, []int64{messages[0].Seq}))
}

func TestWatchTeamStartsWithAResync(t *testing.T) {
	member := serve(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := make(chan client.TeamUpdate, 4)
	go member.WatchTeam(ctx, func(update client.TeamUpdate) { updates <- update })
	select {
	case update := <-updates:
		require.True(t, update.Reset)
		require.Equal(t, "lead", update.Agents[0].Name)
	case <-time.After(5 * time.Second):
		t.Fatal("no resync")
	}
}
