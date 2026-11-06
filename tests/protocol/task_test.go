package protocol_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/protocol"
)

func TestTaskBodyRecoversTheDelegatedPrompt(t *testing.T) {
	for name, identity := range map[string]string{
		"with room to delegate": protocol.ChildIdentity("lead", "agent-1", 1, 2),
		"at the depth limit":    protocol.ChildIdentity("lead", "agent-1", 1, 1),
	} {
		t.Run(name, func(t *testing.T) {
			task := strings.Join(protocol.ChildPrompt(identity, "Count the files.\n\nThen report."), "\n\n")
			require.Equal(t, "Count the files.\n\nThen report.", protocol.TaskBody(task))
		})
	}
}

func TestTaskBodyLeavesPlainTextAlone(t *testing.T) {
	require.Equal(t, "just a prompt", protocol.TaskBody("just a prompt"))
}
