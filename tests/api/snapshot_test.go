package api_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	v1 "github.com/fredrir/dot-agents/internal/gen/dotagents/v1"
	"github.com/fredrir/dot-agents/internal/kernel"
)

// TestSnapshotRedactsAgentIDsWithoutRootToken keeps lease identifiers out of
// member responses: an id plus a guessed small epoch is the impersonation
// capability the kernel rejects, so members must not learn ids at all.
func TestSnapshotRedactsAgentIDsWithoutRootToken(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.call(t, f.root, "subagent", `{"name":"scout","description":"d","prompt":"p"}`)
	child := f.fake.Next(t).Caller(t)

	member := connect.NewRequest(&v1.SnapshotRequest{
		Caller: &v1.Caller{AgentId: child.AgentID, LeaseEpoch: child.Epoch},
	})
	response, err := f.client.Snapshot(ctx, member)
	require.NoError(t, err)
	require.NotEmpty(t, response.Msg.GetAgents())
	for _, agent := range response.Msg.GetAgents() {
		require.Empty(t, agent.GetId(), "member snapshots must not expose lease ids")
		require.NotEmpty(t, agent.GetName())
	}

	root := connect.NewRequest(&v1.SnapshotRequest{Caller: f.root})
	root.Header().Set(kernel.RootTokenHeader, rootToken)
	full, err := f.client.Snapshot(ctx, root)
	require.NoError(t, err)
	require.NotEmpty(t, full.Msg.GetAgents())
	require.NotEmpty(t, full.Msg.GetAgents()[0].GetId(), "the root UI keys views by id")
}

// TestTeamSubscriptionRequiresRootToken stops a member from subscribing to team
// events, which carry every agent id.
func TestTeamSubscriptionRequiresRootToken(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.call(t, f.root, "subagent", `{"name":"scout","description":"d","prompt":"p"}`)
	child := f.fake.Next(t).Caller(t)
	caller := &v1.Caller{AgentId: child.AgentID, LeaseEpoch: child.Epoch}

	stream, err := f.client.Subscribe(ctx, connect.NewRequest(&v1.SubscribeRequest{Caller: caller, Team: true}))
	require.NoError(t, err)
	require.False(t, stream.Receive())
	require.Error(t, stream.Err())
	require.Contains(t, stream.Err().Error(), "root token")
	require.NoError(t, stream.Close())

	// A member's own subscription still starts with its resync.
	own, err := f.client.Subscribe(ctx, connect.NewRequest(&v1.SubscribeRequest{Caller: caller}))
	require.NoError(t, err)
	require.True(t, own.Receive())
	require.NotNil(t, own.Msg().GetResync())
	require.NoError(t, own.Close())
}

// TestMemberAttachCannotBecomeRootAtTheAPIBoundary checks the RPC path used by
// the bridge: claiming the root id without the token is always refused.
func TestMemberAttachCannotBecomeRootAtTheAPIBoundary(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.call(t, f.root, "subagent", `{"name":"scout","description":"d","prompt":"p"}`)
	child := f.fake.Next(t).Caller(t)

	forged := &v1.Caller{AgentId: f.root.GetAgentId(), LeaseEpoch: f.root.GetLeaseEpoch()}
	_, err := f.client.Attach(ctx, connect.NewRequest(&v1.AttachRequest{Caller: forged}))
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	require.Equal(t, connect.CodeInvalidArgument, connectErr.Code())
	require.Contains(t, connectErr.Message(), "UNAUTHORIZED")

	// The forged root claim cannot read team state either.
	_, err = f.client.SendUserMessage(ctx, connect.NewRequest(&v1.SendUserMessageRequest{
		Caller: forged, Agent: "scout", Text: "forged user message",
	}))
	require.ErrorAs(t, err, &connectErr)
	require.Contains(t, connectErr.Message(), "root token")

	// The child's own lease is unaffected.
	inbox, err := f.client.PullInbox(ctx, connect.NewRequest(&v1.PullInboxRequest{
		Caller: &v1.Caller{AgentId: child.AgentID, LeaseEpoch: child.Epoch},
	}))
	require.NoError(t, err)
	require.NotNil(t, inbox.Msg)
}
