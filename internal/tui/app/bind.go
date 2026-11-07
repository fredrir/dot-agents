package app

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

func (m *Model) ownsSession() bool { return !cStateFor(m).bound }

func (m *Model) ApplyAgentEvent(event agent.Event) tea.Cmd { return m.onEvent(event) }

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
