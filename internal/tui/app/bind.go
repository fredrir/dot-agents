package app

// Phase C integration state.
//
// Feature state lives outside the Model struct so phase C can add wiring
// without growing the shared app-core model. Update is single threaded; the
// mutex only protects creation when tests inspect a model from a command.

import (
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/session"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

type cShellRun struct {
	seq       int
	cancel    func()
	command   string
	tool      *transcript.Tool
	cancelled bool
}

type cQueueEdit struct {
	original string
	display  string
}

type cState struct {
	bound      bool
	draftSeq   atomic.Int64
	historySeq atomic.Int64
	shell      *cShellRun
	shellSeq   int
	queue      *cQueueEdit
	keepDraft  string
	turnErr    string
}

var (
	cStatesMu sync.Mutex
	cStates   = map[*Model]*cState{}
)

func cStateFor(m *Model) *cState {
	if m == nil {
		return &cState{}
	}
	cStatesMu.Lock()
	defer cStatesMu.Unlock()
	state, ok := cStates[m]
	if !ok {
		state = &cState{}
		cStates[m] = state
	}
	return state
}

// ownsSession reports whether the app opened the session and must close it.
// Sessions bound directly to an agent in tests are borrowed.
func (m *Model) ownsSession() bool { return !cStateFor(m).bound }

// ApplyAgentEvent feeds one agent event through the shell's normal event path.
// Tests use it to exercise settlement, failure and dequeue behavior without a
// kernel pump.
func (m *Model) ApplyAgentEvent(event agent.Event) tea.Cmd { return m.onEvent(event) }

// BindAgentForTest attaches a root agent without opening a kernel, so tests
// can exercise submission and queued-message editing against a real agent
// queue. The caller owns the agent; the app never closes a borrowed session.
func (m *Model) BindAgentForTest(team string, a *agent.Agent) {
	if a == nil {
		return
	}
	state := cStateFor(m)
	state.bound = true
	m.session = &session.Session{Team: team, Agent: a}
	m.teamID = team
	m.opening = false
	m.recipient = domainRoot
	m.queued = nil
	m.feed.Reset(a.Messages())
	m.view.Reset()
	m.input.Reset()
	m.restoreDraft(domainRoot)
}
