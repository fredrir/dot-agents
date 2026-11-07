package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/tools"
)

func policyCall(name, args string) llm.Part { return call("p1", name, args) }

func jsonString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func policyFor(dir string, mode agent.Mode, grants ...agent.Grant) agent.Policy {
	return agent.Policy{Cwd: dir, Mode: mode, Grants: grants}
}

func requireVerdict(t *testing.T, policy agent.Policy, call llm.Part, want agent.Verdict) agent.PolicyDecision {
	t.Helper()
	decision := policy.Decide(call)
	require.Equal(t, want, decision.Verdict, "tool %s args %s: %s", call.Name, call.Arguments, decision.Reason)
	return decision
}

func TestSmartPolicyAllowsReadsCoordinationAndDelegation(t *testing.T) {
	policy := policyFor(t.TempDir(), agent.ModeSmart)
	for _, tc := range []struct {
		tool string
		args string
		risk agent.ToolClass
	}{
		{"read", `{"path":"a.txt"}`, agent.ToolClassReadOnly},
		{"ls", `{}`, agent.ToolClassReadOnly},
		{"glob", `{"pattern":"**/*.go"}`, agent.ToolClassReadOnly},
		{"grep", `{"pattern":"func"}`, agent.ToolClassReadOnly},
		{"list", `{}`, agent.ToolClassReadOnly},
		{protocol.ToolListAgents, `{}`, agent.ToolClassReadOnly},
		{protocol.ToolTaskList, `{}`, agent.ToolClassReadOnly},
		{protocol.ToolTaskGet, `{"id":"t1"}`, agent.ToolClassReadOnly},
		{protocol.ToolWaitAgent, `{}`, agent.ToolClassReadOnly},
		{protocol.ToolSendMessage, `{"agent":"a","message":"hi"}`, agent.ToolClassDelegation},
		{protocol.ToolInterruptAgent, `{"agent":"a"}`, agent.ToolClassDelegation},
		{protocol.ToolTaskCreate, `{"subject":"s"}`, agent.ToolClassMutating},
		{protocol.ToolTaskUpdate, `{"id":"t1","action":"complete"}`, agent.ToolClassMutating},
		{protocol.ToolPin, `{"text":"note"}`, agent.ToolClassMutating},
		{protocol.ToolUnpin, `{"id":1}`, agent.ToolClassMutating},
		{protocol.ToolAnswerDialog, `{"dialog_id":1,"value":"y"}`, agent.ToolClassMutating},
		{protocol.ToolSubagent, `{"description":"d","prompt":"p"}`, agent.ToolClassDelegation},
		{protocol.ToolSubagentFork, `{"description":"d","prompt":"p"}`, agent.ToolClassDelegation},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			decision := requireVerdict(t, policy, policyCall(tc.tool, tc.args), agent.VerdictAllow)
			require.Equal(t, tc.risk, decision.Risk.Class)
			require.False(t, decision.Risk.Boundary)
		})
	}
}

func TestSmartPolicyWorkspaceBoundary(t *testing.T) {
	dir := t.TempDir()
	policy := policyFor(dir, agent.ModeSmart)

	for _, tc := range []struct {
		name  string
		call  llm.Part
		allow bool
		risk  string
	}{
		{"root file", policyCall("write", `{"path":"a.txt","content":"x"}`), true, "workspace edit"},
		{"nested file", policyCall("edit", `{"path":"src/a.go","old_string":"a","new_string":"b"}`), true, "workspace edit"},
		{"parent path", policyCall("write", `{"path":"../outside.txt","content":"x"}`), false, "outside"},
		{"absolute outside", policyCall("write", `{"path":"/tmp/outside.txt","content":"x"}`), false, "outside"},
		{"git metadata", policyCall("write", `{"path":".git/config","content":"x"}`), false, "protected"},
		{"agents state", policyCall("write", `{"path":".agents/state.json","content":"x"}`), false, "protected"},
		{"dotenv", policyCall("write", `{"path":".env","content":"TOKEN=x"}`), false, "protected"},
		{"dotenv local", policyCall("write", `{"path":"config/.env.local","content":"x"}`), false, "protected"},
		{"secrets dir", policyCall("write", `{"path":"secrets/token","content":"x"}`), false, "protected"},
		{"private key", policyCall("write", `{"path":"id_rsa","content":"x"}`), false, "protected"},
		{"pem file", policyCall("write", `{"path":"certs/server.pem","content":"x"}`), false, "protected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decision := policy.Decide(tc.call)
			if tc.allow {
				require.Equal(t, agent.VerdictAllow, decision.Verdict, decision.Reason)
				require.False(t, decision.Risk.Boundary)
				require.True(t, decision.Risk.Reversible)
			} else {
				require.Equal(t, agent.VerdictAsk, decision.Verdict, decision.Reason)
				require.True(t, decision.Risk.Boundary)
				require.False(t, decision.Risk.Reversible)
				require.Contains(t, strings.ToLower(decision.Risk.Reason), tc.risk)
			}
		})
	}
}

func TestSmartPolicyProtectsHomeCredentials(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	policy := policyFor(home, agent.ModeSmart)
	for _, path := range []string{".ssh/config", ".aws/credentials", ".config/gcloud/application_default_credentials.json"} {
		decision := policy.Decide(policyCall("write", `{"path":"`+path+`","content":"x"}`))
		require.Equal(t, agent.VerdictAsk, decision.Verdict, path)
		require.True(t, decision.Risk.Boundary, path)
		require.Contains(t, decision.Risk.Reason, "protected")
	}
}

func TestSmartPolicyBashAllowList(t *testing.T) {
	dir := t.TempDir()
	policy := policyFor(dir, agent.ModeSmart)
	safe := []string{
		"go test ./...",
		"go build ./...",
		"go vet ./...",
		"go test ./... 2>&1",
		"bun test",
		"bun test ./tests/agent/...",
		"bun check",
		"bun run test",
		"bun run check",
		"bun run lint",
		"bun run format",
		"bun run build",
		"go test ./... | tail -20",
		"rg foo | head -n 5",
		"bun run build 2>&1 | tail -5",
		"git status",
		"git status --short",
		"git diff --stat",
		"git log --oneline -5",
		"git show HEAD",
		"git branch -a",
		"rg foo",
		"grep foo a.txt",
		"ls -la",
		"cat a.txt",
		"head -n 5 a.txt",
		"tail -n 5 a.txt",
		"wc -l a.txt",
		"find . -name '*.go'",
		"sed -n '1,5p' a.txt",
		"pwd",
		"echo hi",
		"printf '%s\\n' hi",
		"which go",
		"command -v go",
		"test -f a.txt",
		"true",
		"false",
		"mkdir -p sub",
		"touch new.txt",
	}
	for _, command := range safe {
		t.Run(command, func(t *testing.T) {
			decision := requireVerdict(t, policy, policyCall("bash", `{"command":`+jsonString(command)+`}`), agent.VerdictAllow)
			require.False(t, decision.Risk.Boundary, decision.Risk.Reason)
		})
	}

	unsafe := []string{
		"go run main.go",
		"go test -exec ./evil",
		"go test -toolexec=./evil",
		"go vet -vettool ./evil",
		"go install ./...",
		"go get example.com/x",
		"rg --pre ./evil foo",
		"git status --output=out.txt",
		"git diff --ext-diff",
		"git commit -m x",
		"git push",
		"git reset --hard",
		"git clean -fd",
		"git checkout main",
		"git branch -D main",
		"git branch newbranch",
		"find . -delete",
		"find . -exec rm {} +",
		"sed -i s/a/b/ a.txt",
		"sed -n -i s/a/b/ a.txt",
		"sed -ni s/a/b/ a.txt",
		"sed -n 1e id",
		"sed -n s/a/b/e a.txt",
		"sed -n 1w out.txt a.txt",
		"sed -n -f script.sed a.txt",
		"mkdir ../outside",
		"touch /tmp/outside.txt",
		"curl https://example.com",
		"wget https://example.com",
		"ssh host",
		"scp a host:b",
		"npm install",
		"pnpm add x",
		"yarn install",
		"bun install",
		"pip install x",
		"uv pip install x",
		"docker ps",
		"kubectl get pods",
		"helm list",
		"terraform plan",
		"sudo ls",
		"chmod +x a",
		"chown me a",
		"rm -rf build",
		"mv a b",
		"cp a b",
		"FOO=1 go test ./...",
		"echo hi && rm a",
		"echo hi || true",
		"echo hi; rm a",
		"cat a.txt | sh",
		"ls | xargs rm",
		"bun run build | tee out.txt",
		"bun install",
		"bunx vitest",
		"bun x vitest",
		"bun run dev",
		"bun run",
		"go fmt ./...",
		"ls |",
		"2>&1",
		"ls | 2>&1",
		"echo hi > a",
		"echo hi < a",
		"echo $(whoami)",
		"echo `whoami`",
		"echo hi\nrm a",
		"ls &",
	}
	for _, command := range unsafe {
		t.Run("unsafe/"+command, func(t *testing.T) {
			decision := requireVerdict(t, policy, policyCall("bash", `{"command":`+jsonString(command)+`}`), agent.VerdictAsk)
			require.True(t, decision.Risk.Boundary, decision.Risk.Reason)
			require.NotEmpty(t, decision.Risk.Reason)
		})
	}
}

// TestBashParserHandlesDegenerateCommands makes sure normalization and
// pipeline splitting never panic or produce an allow without a reason.
func TestBashParserHandlesDegenerateCommands(t *testing.T) {
	policy := policyFor(t.TempDir(), agent.ModeSmart)
	for _, command := range []string{
		"", "   ", "\n", "\r\n", "|", "||", "a |", "| a", "a || b", "2>&1", "ls | 2>&1",
		"echo 2>&1", "2>&1 echo", "echo hi 2>&1 && rm a", "git log 2>&1 | head",
	} {
		t.Run(command, func(t *testing.T) {
			decision := policy.Decide(policyCall("bash", `{"command":`+jsonString(command)+`}`))
			require.NotEqual(t, agent.VerdictDeny, decision.Verdict)
			require.NotEmpty(t, decision.Reason)
		})
	}
}

func TestPolicyGrantScope(t *testing.T) {
	dir := t.TempDir()
	grants := []agent.Grant{
		{Tool: "bash", Pattern: "go test *"},
		{Tool: "bash", Pattern: "git status *"},
		{Tool: "bash", Pattern: "find *"},
		{Tool: "bash", Pattern: "git branch *"},
		{Tool: "bash", Pattern: "sed *"},
		{Tool: "bash", Pattern: "rm -rf build"},
		{Tool: "edit", Pattern: "src/**"},
		{Tool: "edit", Pattern: "a.txt"},
	}
	policy := policyFor(dir, agent.ModeNormal, grants...)

	allow := []llm.Part{
		policyCall("bash", `{"command":"go test ./..."}`),
		policyCall("bash", `{"command":"go test"}`),
		policyCall("bash", `{"command":"git status --short"}`),
		policyCall("bash", `{"command":"find . -name x"}`),
		policyCall("bash", `{"command":"git branch -a"}`),
		policyCall("bash", `{"command":"sed -n 1p a"}`),
		policyCall("bash", `{"command":"rm -rf build"}`),
		policyCall("edit", `{"path":"src/a.go","old_string":"a","new_string":"b"}`),
		policyCall("edit", `{"path":"src/sub/a.go","old_string":"a","new_string":"b"}`),
		policyCall("edit", `{"path":"a.txt","old_string":"a","new_string":"b"}`),
	}
	for _, call := range allow {
		requireVerdict(t, policy, call, agent.VerdictAllow)
	}

	ask := []llm.Part{
		policyCall("bash", `{"command":"git push"}`),
		policyCall("bash", `{"command":"go testx ./..."}`),
		policyCall("bash", `{"command":"go test -exec ./evil"}`),
		policyCall("bash", `{"command":"find . -delete"}`),
		policyCall("bash", `{"command":"git branch -D main"}`),
		policyCall("bash", `{"command":"sed -i s/a/b/ a"}`),
		policyCall("bash", `{"command":"rm -rf /"}`),
		policyCall("edit", `{"path":"other/a.go","old_string":"a","new_string":"b"}`),
		policyCall("edit", `{"path":"src/.env","old_string":"a","new_string":"b"}`),
		policyCall("edit", `{"path":"b.txt","old_string":"a","new_string":"b"}`),
	}
	for _, call := range ask {
		requireVerdict(t, policy, call, agent.VerdictAsk)
	}

	toolWide := policyFor(dir, agent.ModeNormal, agent.Grant{Tool: "custom"})
	requireVerdict(t, toolWide, policyCall("custom", `{}`), agent.VerdictAllow)
}

func TestPolicyModeMatrix(t *testing.T) {
	dir := t.TempDir()
	calls := []struct {
		name string
		call llm.Part
	}{
		{"read", policyCall("read", `{"path":"a.txt"}`)},
		{"edit inside", policyCall("edit", `{"path":"a.txt","old_string":"a","new_string":"b"}`)},
		{"edit outside", policyCall("write", `{"path":"../x.txt","content":"x"}`)},
		{"bash safe", policyCall("bash", `{"command":"go test ./..."}`)},
		{"bash risky", policyCall("bash", `{"command":"curl https://example.com"}`)},
		{"delegation", policyCall(protocol.ToolSubagent, `{"description":"d","prompt":"p"}`)},
		{"coordination", policyCall(protocol.ToolTaskUpdate, `{"id":"t1","action":"complete"}`)},
		{"unknown", policyCall("custom", `{}`)},
	}
	want := map[agent.Mode][]agent.Verdict{
		agent.ModeSmart: {
			agent.VerdictAllow, agent.VerdictAllow, agent.VerdictAsk, agent.VerdictAllow,
			agent.VerdictAsk, agent.VerdictAllow, agent.VerdictAllow, agent.VerdictAsk,
		},
		agent.ModeNormal: {
			agent.VerdictAllow, agent.VerdictAsk, agent.VerdictAsk, agent.VerdictAsk,
			agent.VerdictAsk, agent.VerdictAsk, agent.VerdictAsk, agent.VerdictAsk,
		},
		agent.ModePlan: {
			agent.VerdictAllow, agent.VerdictDeny, agent.VerdictDeny, agent.VerdictDeny,
			agent.VerdictDeny, agent.VerdictDeny, agent.VerdictDeny, agent.VerdictDeny,
		},
		agent.ModeAuto: {
			agent.VerdictAllow, agent.VerdictAllow, agent.VerdictAllow, agent.VerdictAllow,
			agent.VerdictAllow, agent.VerdictAllow, agent.VerdictAllow, agent.VerdictAllow,
		},
	}
	for mode, verdicts := range want {
		t.Run(string(mode), func(t *testing.T) {
			policy := policyFor(dir, mode)
			for i, tc := range calls {
				decision := requireVerdict(t, policy, tc.call, verdicts[i])
				if mode == agent.ModePlan && verdicts[i] == agent.VerdictDeny {
					require.Equal(t, "plan mode", decision.Reason)
				}
			}
		})
	}
}

func TestPolicyGrantDerivation(t *testing.T) {
	dir := t.TempDir()
	policy := policyFor(dir, agent.ModeSmart)
	for _, tc := range []struct {
		call llm.Part
		want string
	}{
		{policyCall("edit", `{"path":"src/a.go","old_string":"a","new_string":"b"}`), "src/**"},
		{policyCall("write", `{"path":"a.txt","content":"x"}`), "a.txt"},
		{policyCall("write", `{"path":".git/config","content":"x"}`), filepath.ToSlash(filepath.Join(dir, ".git/config"))},
		{policyCall("write", `{"path":"../x.txt","content":"x"}`), filepath.ToSlash(filepath.Join(filepath.Dir(dir), "x.txt"))},
		{policyCall("bash", `{"command":"go test ./..."}`), "go test *"},
		{policyCall("bash", `{"command":"git status --short"}`), "git status *"},
		{policyCall("bash", `{"command":"rg foo"}`), "rg *"},
		{policyCall("bash", `{"command":"rm -rf build"}`), "rm -rf build"},
		{policyCall("bash", `{"command":"echo hi"}`), "echo *"},
		{policyCall(protocol.ToolTaskUpdate, `{"id":"t1","action":"complete"}`), ""},
	} {
		grant := policy.GrantFor(tc.call)
		require.Equal(t, tc.call.Name, grant.Tool)
		require.Equal(t, tc.want, grant.Pattern, "%s %s", tc.call.Name, tc.call.Arguments)
		require.False(t, grant.Created.IsZero())
	}

	malformed := policy.GrantFor(policyCall("edit", `{}`))
	require.Empty(t, malformed.Pattern, "a malformed path must not become a tool-wide grant")
}

func TestAgentPolicySnapshotAndExplain(t *testing.T) {
	dir := t.TempDir()
	r := newSafety(t, safetyArgs{dir: dir, root: true})

	policy := r.agent.Policy()
	require.Equal(t, dir, policy.Cwd)
	require.Equal(t, agent.ModeSmart, policy.Mode)
	require.Empty(t, policy.Grants)

	risk, decision := r.agent.Explain(policyCall("edit", `{"path":"a.txt","old_string":"a","new_string":"b"}`))
	require.Equal(t, agent.VerdictAllow, decision.Verdict)
	require.True(t, decision.Allowed())
	require.False(t, decision.NeedsApproval())
	require.Equal(t, agent.ToolClassMutating, risk.Class)
	require.True(t, risk.Reversible)
	require.False(t, risk.Boundary)
	require.Equal(t, "workspace edit", risk.Reason)

	risk, decision = r.agent.Explain(policyCall("bash", `{"command":"echo hi > a.txt"}`))
	require.Equal(t, agent.VerdictAsk, decision.Verdict)
	require.True(t, risk.Boundary)
	require.Contains(t, risk.Reason, "metacharacter")
}

func TestChildApprovalAskBecomesDenial(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	r := newSafety(t, safetyArgs{
		dir: dir, root: false, mode: agent.ModeSmart,
		steps: []step{
			{calls: []llm.Part{
				call("c1", "write", `{"path":`+jsonString(outside)+`,"content":"escaped"}`),
			}},
			{text: "I could not write outside the workspace"},
		},
	})
	r.submit("write outside")
	r.settled(t, 1)

	_, err := os.Stat(outside)
	require.ErrorIs(t, err, os.ErrNotExist)
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 1)
	require.Contains(t, results[0].Parts[0].Text, "approval required by the parent/user for write")
	require.Contains(t, results[0].Parts[0].Text, "choose a safer alternative or report back")
	require.Equal(t, "approval required", results[0].Parts[0].Summary)
	_, requested := r.events.find(agent.EventApprovalRequested)
	require.False(t, requested)
}

// TestChildPolicyBlocksDoNotTripTheDenialBrake keeps a child from pausing
// itself over policy boundaries. Only the user declining an approval may do
// that; a child's block is deterministic and does not need the brake.
func TestChildPolicyBlocksDoNotTripTheDenialBrake(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	calls := make([]llm.Part, 0, 5)
	for i := range 5 {
		calls = append(calls, call("c"+string(rune('1'+i)), "write",
			`{"path":`+jsonString(outside)+`,"content":"x"}`))
	}
	r := newSafety(t, safetyArgs{
		dir: dir, root: false, mode: agent.ModeSmart,
		steps: []step{{calls: calls}, {text: "reported back"}},
	})
	r.submit("write outside")
	r.settled(t, 1)

	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 5)
	for i, result := range results {
		require.Equal(t, "approval required", result.Parts[0].Summary, "call %d", i)
	}
	require.Equal(t, 2, r.provider.count(), "the turn keeps going after five policy blocks")
	_, err := os.Stat(outside)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestManualChildAskBecomesDenial(t *testing.T) {
	dir := t.TempDir()
	r := newSafety(t, safetyArgs{
		dir: dir, root: false, mode: agent.ModeNormal,
		steps: []step{
			{calls: []llm.Part{call("c1", "write", `{"path":"a.txt","content":"x"}`)}},
			{text: "reported back"},
		},
	})
	r.submit("write")
	r.settled(t, 1)

	_, err := os.Stat(filepath.Join(dir, "a.txt"))
	require.ErrorIs(t, err, os.ErrNotExist)
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 1)
	require.Contains(t, results[0].Parts[0].Text, "approval required by the parent/user")
}

func TestSmartRootOutsideEditAsksAndCanBeDenied(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeSmart,
		steps: []step{
			{calls: []llm.Part{call("c1", "write", `{"path":`+jsonString(outside)+`,"content":"escaped"}`)}},
			{text: "not changed"},
		},
	})
	r.submit("write outside")
	requested := r.awaitEvent(t, agent.EventApprovalRequested)
	require.NotNil(t, requested.Approval)
	require.True(t, requested.Approval.Risk.Boundary)
	require.False(t, requested.Approval.Reversible)
	require.Contains(t, strings.ToLower(requested.Approval.Reason), "outside")
	r.agent.Decide(requested.Approval.CallID, agent.Deny)
	r.settled(t, 1)

	_, err := os.Stat(outside)
	require.ErrorIs(t, err, os.ErrNotExist)
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 1)
	require.Equal(t, "denied", results[0].Parts[0].Summary)
}

func TestApprovalTimeoutDenies(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvalTimeout: 100 * time.Millisecond,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "ok"},
		},
	})
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "hello\n", readTestFile(t, path))
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 1)
	require.Contains(t, results[0].Parts[0].Text, "approval timed out; no changes were made")
	require.Equal(t, "timed out", results[0].Parts[0].Summary)
	require.Empty(t, r.agent.PendingApprovals())
	resolved := r.awaitEvent(t, agent.EventApprovalResolved)
	require.Equal(t, agent.Deny, resolved.Decision)
	require.True(t, resolved.TimedOut)
	require.False(t, resolved.Cancelled)
}

func TestDenialBrakePausesAndEndsTurn(t *testing.T) {
	dir := t.TempDir()
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.Deny, nil
	}}
	calls := make([]llm.Part, 0, 6)
	for i := range 6 {
		calls = append(calls, call("c"+string(rune('1'+i)), "write",
			`{"path":"f`+string(rune('1'+i))+`.txt","content":"x"}`))
	}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{{calls: calls}, {text: "should not be requested"}},
	})
	r.submit("write many")
	r.settled(t, 1)

	require.Len(t, approvals.seen(), 3, "three consecutive denials trip the brake")
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 6)
	for i, result := range results {
		if i < 3 {
			require.Equal(t, "denied", result.Parts[0].Summary, "call %d", i)
			continue
		}
		require.Equal(t, "paused", result.Parts[0].Summary, "call %d", i)
		require.Contains(t, result.Parts[0].Text, "paused after repeated denials; ask the user for direction")
	}
	require.Equal(t, 1, r.provider.count(), "the turn ends instead of asking the model again")
	assertToolExchangesComplete(t, r.agent.Messages())
	for i := range 6 {
		_, err := os.Stat(filepath.Join(dir, "f"+string(rune('1'+i))+".txt"))
		require.ErrorIs(t, err, os.ErrNotExist)
	}
}

func TestDenialBrakeCountsTotalDenialsPerTurn(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.Deny, nil
	}}
	// Alternate denied writes with allowed reads so the consecutive-denial
	// threshold never trips; only the total-per-turn counter can pause this run.
	calls := make([]llm.Part, 0, 42)
	for i := range 21 {
		id := string(rune('a' + i))
		calls = append(calls,
			call("w"+id, "write", `{"path":"f`+id+`.txt","content":"x"}`),
			call("r"+id, "read", `{"path":"a.txt"}`),
		)
	}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{{calls: calls}, {text: "unreachable"}},
	})
	r.submit("write many")
	r.settled(t, 1)

	require.Len(t, approvals.seen(), 20, "the total-per-turn threshold is reached without three denials in a row")
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 42)
	for i := 39; i < 42; i++ {
		require.Equal(t, "paused", results[i].Parts[0].Summary, "call %d", i)
	}
	require.Equal(t, 1, r.provider.count())
	assertToolExchangesComplete(t, r.agent.Messages())
}

func TestApprovalPreviewShowsFullBashCommand(t *testing.T) {
	dir := t.TempDir()
	command := "echo " + strings.Repeat("x", 3000)
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.Deny, nil
	}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "bash", `{"command":`+jsonString(command)+`}`)}},
			{text: "denied"},
		},
	})
	r.submit("run it")
	r.settled(t, 1)

	requests := approvals.seen()
	require.Len(t, requests, 1)
	require.True(t, strings.HasPrefix(requests[0].Preview, "$ "))
	require.Contains(t, requests[0].Preview, command, "the dialog shows the whole command")
	require.Equal(t, "echo *", requests[0].Pattern)
	require.True(t, requests[0].Reversible)
	require.Equal(t, agent.ToolClassMutating, requests[0].Risk.Class)
	require.Contains(t, requests[0].Risk.Reason, "read-only bash")
	require.NotEmpty(t, requests[0].Reason)
}

func TestApprovalPreviewTruncatesVeryLongCommand(t *testing.T) {
	dir := t.TempDir()
	command := "echo " + strings.Repeat("y", 5000)
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.Deny, nil
	}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "bash", `{"command":`+jsonString(command)+`}`)}},
			{text: "denied"},
		},
	})
	r.submit("run it")
	r.settled(t, 1)

	preview := approvals.seen()[0].Preview
	require.Contains(t, preview, "... (truncated;")
	require.Less(t, len(preview), len(command))
}

func TestGrantsPersistenceRevokeAndClear(t *testing.T) {
	r := newSafety(t, safetyArgs{dir: t.TempDir(), root: true})
	grant := agent.Grant{Tool: "edit", Pattern: "src/**", Class: agent.ToolClassMutating}
	r.agent.SetGrants([]agent.Grant{grant})
	grants := r.agent.Grants()
	require.Len(t, grants, 1)
	require.Equal(t, grant.Tool, grants[0].Tool)
	require.Equal(t, grant.Pattern, grants[0].Pattern)
	grants[0].Pattern = "mutated"
	require.Equal(t, "src/**", r.agent.Grants()[0].Pattern, "Grants returns a copy")

	require.True(t, r.agent.RevokeGrant(grant))
	require.Empty(t, r.agent.Grants())
	require.False(t, r.agent.RevokeGrant(grant))

	r.agent.SetAlwaysAllowed("bash", agent.ToolClassMutating) //nolint:staticcheck // the deprecated escape hatch is under test
	grants = r.agent.Grants()
	require.Len(t, grants, 1)
	require.Equal(t, "bash", grants[0].Tool)
	require.Empty(t, grants[0].Pattern, "the deprecated escape hatch is a tool-wide grant")
	require.False(t, grants[0].Created.IsZero())

	r.agent.ClearGrants()
	require.Empty(t, r.agent.Grants())
}

func TestGrantIsCheckedBeforeAsking(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "src"), 0o755))
	path := writeTestFile(t, filepath.Join(dir, "src"), "a.txt", "hello\n")
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.Deny, nil
	}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"src/a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.agent.SetGrants([]agent.Grant{{Tool: "edit", Pattern: "src/**", Class: agent.ToolClassMutating}})
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "bye\n", readTestFile(t, path))
	require.Empty(t, approvals.seen(), "a matching grant is checked before asking")
}

func TestSetAlwaysAllowedBroadGrantRunsWithoutAsking(t *testing.T) {
	dir := t.TempDir()
	path := writeTestFile(t, dir, "a.txt", "hello\n")
	approvals := &fakeApprovals{decide: func(agent.ApprovalRequest) (agent.Decision, error) {
		return agent.Deny, nil
	}}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeNormal, approvals: approvals,
		steps: []step{
			{calls: []llm.Part{call("c1", "edit", `{"path":"a.txt","old_string":"hello","new_string":"bye"}`)}},
			{text: "done"},
		},
	})
	r.agent.SetAlwaysAllowed("edit", agent.ToolClassMutating) //nolint:staticcheck // the deprecated escape hatch is under test
	r.submit("change it")
	r.settled(t, 1)

	require.Equal(t, "bye\n", readTestFile(t, path))
	require.Empty(t, approvals.seen())
}

type customTool struct {
	runs *int
	name string
}

func (t customTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: t.name, Description: "Custom test tool.", Parameters: json.RawMessage(`{"type":"object"}`)}
}

func (t customTool) Label(json.RawMessage) string { return t.name }

func (t customTool) Run(context.Context, json.RawMessage) tools.Result {
	*t.runs++
	return tools.Result{Text: "custom ran", Summary: "ok"}
}

func TestUnknownCustomToolAsks(t *testing.T) {
	dir := t.TempDir()
	runs := 0
	approvals := &fakeApprovals{}
	r := newSafety(t, safetyArgs{
		dir: dir, root: true, mode: agent.ModeSmart, approvals: approvals,
		local: []tools.Tool{customTool{runs: &runs, name: "custom"}},
		steps: []step{
			{calls: []llm.Part{call("c1", "custom", `{"x":1}`)}},
			{text: "done"},
		},
	})
	r.submit("use custom")
	r.settled(t, 1)

	require.Equal(t, 1, runs)
	requests := approvals.seen()
	require.Len(t, requests, 1)
	require.Equal(t, agent.ToolClassOther, requests[0].Class)
	require.True(t, requests[0].Risk.Boundary)
	require.Contains(t, requests[0].Reason, "unknown tool")
	require.Empty(t, requests[0].Pattern)
	require.Contains(t, toolResultMessages(r.base.transcript("session"))[0].Parts[0].Text, "custom ran")
}

func TestUnknownCustomToolIsDeniedInPlanMode(t *testing.T) {
	dir := t.TempDir()
	runs := 0
	r := newSafety(t, safetyArgs{
		dir: dir, mode: agent.ModePlan,
		local: []tools.Tool{customTool{runs: &runs, name: "custom"}},
		steps: []step{
			{calls: []llm.Part{call("c1", "custom", `{}`)}},
			{text: "plan"},
		},
	})
	r.submit("use custom")
	r.settled(t, 1)

	require.Zero(t, runs)
	results := toolResultMessages(r.base.transcript("session"))
	require.Len(t, results, 1)
	require.Contains(t, results[0].Parts[0].Text, "plan mode: no changes were made")
	require.Contains(t, results[0].Parts[0].Text, "other")
}

func TestPlanModeStillAllowsReadsInPolicy(t *testing.T) {
	policy := policyFor(t.TempDir(), agent.ModePlan)
	requireVerdict(t, policy, policyCall("read", `{"path":"a.txt"}`), agent.VerdictAllow)
	requireVerdict(t, policy, policyCall(protocol.ToolListAgents, `{}`), agent.VerdictAllow)
	requireVerdict(t, policy, policyCall("write", `{"path":"a.txt","content":"x"}`), agent.VerdictDeny)

	granted := policyFor(t.TempDir(), agent.ModePlan, agent.Grant{Tool: "edit", Pattern: "src/**"})
	requireVerdict(t, granted, policyCall("edit", `{"path":"src/a.go","old_string":"a","new_string":"b"}`), agent.VerdictDeny)
}

func TestParseModeIncludesSmartDefault(t *testing.T) {
	mode, ok := agent.ParseMode("")
	require.True(t, ok)
	require.Equal(t, agent.ModeSmart, mode)
	mode, ok = agent.ParseMode("smart")
	require.True(t, ok)
	require.Equal(t, agent.ModeSmart, mode)
	for _, value := range []string{"normal", "plan", "auto"} {
		mode, ok = agent.ParseMode(value)
		require.True(t, ok, value)
		require.Equal(t, agent.Mode(value), mode)
	}
	_, ok = agent.ParseMode("bogus")
	require.False(t, ok)
}

// TestBashLexerRechecksQuotedWords pins the bypasses that the old whitespace
// splitter auto-allowed: quotes hid dangerous flags from the analyser, and
// expansions decided a path at run time.
func TestBashLexerRechecksQuotedWords(t *testing.T) {
	policy := policyFor(t.TempDir(), agent.ModeSmart)
	ask := []string{
		`find . '-delete'`,
		`find . "-delete"`,
		`find . \-delete`,
		`sed -n 's/secret/pwned/e' a.txt`,
		`sed -n '1w out.txt' a.txt`,
		`go test '-exec' /tmp/evil ./...`,
		`go test "-exec=/tmp/evil" ./...`,
		`git diff '--output=/tmp/x'`,
		`rg '--pre' ./evil foo`,
		`touch "/tmp/escape"`,
		`touch '/tmp/escape'`,
		`touch $HOME/x`,
		`touch ${HOME}/x`,
		`touch ~/x`,
		`touch 'a'$'\x2f'outside`,
		`echo hi > 'a'`,
	}
	for _, command := range ask {
		t.Run("ask/"+command, func(t *testing.T) {
			decision := requireVerdict(t, policy, policyCall("bash", `{"command":`+jsonString(command)+`}`), agent.VerdictAsk)
			require.True(t, decision.Risk.Boundary, decision.Risk.Reason)
		})
	}

	// A standing prefix grant only covers commands the parser still considers
	// safe, so quoting a dangerous flag cannot ride on "find *".
	granted := policyFor(t.TempDir(), agent.ModeNormal, agent.Grant{Tool: "bash", Pattern: "find *"})
	requireVerdict(t, granted, policyCall("bash", `{"command":"find . -name a"}`), agent.VerdictAllow)
	requireVerdict(t, granted, policyCall("bash", `{"command":"find . '-delete'"}`), agent.VerdictAsk)

	allow := []string{
		"find . -name '*.go'",
		"sed -n '1,5p' a.txt",
		"printf '%s\\n' hi",
		"go test ./...",
		"git status --short",
		"rg 'func main' .",
		"touch new.txt",
	}
	for _, command := range allow {
		t.Run("allow/"+command, func(t *testing.T) {
			decision := requireVerdict(t, policy, policyCall("bash", `{"command":`+jsonString(command)+`}`), agent.VerdictAllow)
			require.False(t, decision.Risk.Boundary, decision.Risk.Reason)
		})
	}
}

// TestPolicyResolvesSymlinkTargets makes a workspace symlink to an outside or
// protected file a boundary, instead of trusting the textual path.
func TestPolicyResolvesSymlinkTargets(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	policy := policyFor(workspace, agent.ModeSmart)

	outsideFile := filepath.Join(outside, "loot.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("x"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(workspace, "escape")))
	require.NoError(t, os.Symlink(outsideFile, filepath.Join(workspace, "loot-link")))

	for _, path := range []string{"escape/new.txt", "loot-link"} {
		decision := requireVerdict(t, policy, policyCall("write", `{"path":`+jsonString(path)+`,"content":"x"}`), agent.VerdictAsk)
		require.Contains(t, decision.Risk.Reason, "outside", path)
	}
	// mkdir/touch arguments follow the same rule.
	for _, command := range []string{"touch escape/new.txt", "mkdir escape/sub"} {
		decision := requireVerdict(t, policy, policyCall("bash", `{"command":`+jsonString(command)+`}`), agent.VerdictAsk)
		require.True(t, decision.Risk.Boundary, decision.Risk.Reason)
	}

	// A link to a protected target inside the workspace, including a dangling
	// link whose target a write would create.
	require.NoError(t, os.MkdirAll(filepath.Join(workspace, ".git"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(workspace, ".git", "config"), filepath.Join(workspace, "settings")))
	require.NoError(t, os.Symlink(filepath.Join(workspace, ".git", "newfile"), filepath.Join(workspace, "creds")))
	for _, path := range []string{"settings", "creds"} {
		decision := requireVerdict(t, policy, policyCall("edit", `{"path":`+jsonString(path)+`,"old_string":"a","new_string":"b"}`), agent.VerdictAsk)
		require.Contains(t, decision.Risk.Reason, "protected", path)
	}

	// A link that stays inside the workspace is still an ordinary edit.
	require.NoError(t, os.MkdirAll(filepath.Join(workspace, "src"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(workspace, "src"), filepath.Join(workspace, "alias")))
	requireVerdict(t, policy, policyCall("write", `{"path":"alias/b.go","content":"x"}`), agent.VerdictAllow)

	// A directory-glob grant does not cover a protected file reached by link.
	granted := policyFor(workspace, agent.ModeNormal, agent.Grant{Tool: "write", Pattern: "src/**"})
	requireVerdict(t, granted, policyCall("write", `{"path":"src/ok.go","content":"x"}`), agent.VerdictAllow)
}
