package domain_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
)

func TestChooseChildNameDefaultsToFirstFreeOrdinal(t *testing.T) {
	name, err := domain.ChooseChildName("", map[string]bool{"agent-1": true, "agent-3": true})
	require.NoError(t, err)
	require.Equal(t, "agent-2", name)
}

func TestChooseChildNameValidates(t *testing.T) {
	_, err := domain.ChooseChildName("Lead", nil)
	require.Equal(t, domain.CodeInvalidAgentName, domain.CodeOf(err))
	_, err = domain.ChooseChildName("lead", nil)
	require.Equal(t, domain.CodeInvalidAgentName, domain.CodeOf(err))
	_, err = domain.ChooseChildName("reviewer", map[string]bool{"reviewer": true})
	require.Equal(t, domain.CodeDuplicateAgentName, domain.CodeOf(err))
	name, err := domain.ChooseChildName("reviewer", nil)
	require.NoError(t, err)
	require.Equal(t, "reviewer", name)
}

func TestAddressesAndPaths(t *testing.T) {
	require.Equal(t, "lead", domain.Address(""))
	require.Equal(t, "a/b", domain.Address("a/b"))
	require.Empty(t, domain.PathOf("lead"))
	require.Equal(t, "a/b", domain.JoinPath("a", "b"))
	require.Equal(t, "a", domain.JoinPath("", "a"))
}

func TestIsAncestorPath(t *testing.T) {
	require.True(t, domain.IsAncestorPath("", "a"))
	require.True(t, domain.IsAncestorPath("a", "a/b/c"))
	require.False(t, domain.IsAncestorPath("a", "a"))
	require.False(t, domain.IsAncestorPath("a", "ab"))
	require.False(t, domain.IsAncestorPath("a/b", "a"))
}

func TestStatusModelFacing(t *testing.T) {
	for _, status := range []domain.Status{domain.StatusQueued, domain.StatusStarting, domain.StatusRunning} {
		require.Equal(t, "running", status.ModelFacing())
	}
	require.Equal(t, "inactive", domain.StatusIdle.ModelFacing())
	require.Equal(t, "inactive", domain.StatusStopped.ModelFacing())
}
