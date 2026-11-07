package bench_test

// Smart-policy benchmarks for the decision path added with the safety overhaul.
// Every operation evaluates 1,000 realistic tool calls, and the custom
// "ns/decision" metric is the per-call cost so the <10µs target is visible.

import (
	"fmt"
	"testing"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
)

const benchPolicyCwd = "/work/project"

func benchPolicyCalls() []llm.Part {
	specs := []struct {
		name string
		args string
	}{
		{name: "read", args: `{"path":"internal/tui/app/view.go"}`},
		{name: "read", args: `{"path":"internal/agent/policy.go","offset":1,"limit":200}`},
		{name: "bash", args: `{"command":"go test ./..."}`},
		{name: "bash", args: `{"command":"rg -n needle internal"}`},
		{name: "bash", args: `{"command":"git status --short"}`},
		{name: "bash", args: `{"command":"git diff --stat"}`},
		{name: "bash", args: `{"command":"ls -la internal/tui"}`},
		{name: "bash", args: `{"command":"cat go.mod"}`},
		{name: "bash", args: `{"command":"go build ./..."}`},
		{name: "bash", args: `{"command":"make test"}`},
		{name: "bash", args: `{"command":"rm -rf build"}`},
		{name: "bash", args: `{"command":"curl https://example.test/api"}`},
		{name: "bash", args: `{"command":"sudo systemctl restart dot-agents"}`},
		{name: "bash", args: `{"command":"go test ./... | tee test.log"}`},
		{name: "edit", args: `{"path":"internal/tui/app/view.go","old_string":"old","new_string":"new"}`},
		{name: "edit", args: `{"path":"internal/agent/policy.go","old_string":"old","new_string":"new"}`},
		{name: "edit", args: `{"path":"/etc/passwd","old_string":"old","new_string":"new"}`},
		{name: "write", args: `{"path":"internal/tui/app/new.go","content":"package app\n"}`},
		{name: "write", args: `{"path":"/tmp/outside.txt","content":"outside"}`},
		{name: "send_message", args: `{"agent":"helper","message":"check the diff"}`},
		{name: "task_create", args: `{"subject":"review","description":"review the diff"}`},
		{name: "mcp__unknown", args: `{"query":"x"}`},
	}
	calls := make([]llm.Part, 0, 1000)
	for i := 0; i < 1000; i++ {
		spec := specs[i%len(specs)]
		calls = append(calls, llm.Part{
			Kind: llm.PartToolCall, ID: fmt.Sprintf("call-%d", i),
			Name: spec.name, Arguments: spec.args,
		})
	}
	return calls
}

func benchPolicyGrants() []agent.Grant {
	grants := make([]agent.Grant, 0, 50)
	for i := 0; i < 48; i++ {
		grants = append(grants, agent.Grant{
			Tool: "edit", Pattern: fmt.Sprintf("internal/pkg%02d/**", i),
			Class: agent.ToolClassMutating, Created: benchNow,
		})
	}
	grants = append(grants,
		agent.Grant{Tool: "bash", Pattern: "go test *", Class: agent.ToolClassMutating, Created: benchNow},
		agent.Grant{Tool: "bash", Pattern: "git status", Class: agent.ToolClassMutating, Created: benchNow},
	)
	return grants
}

// BenchmarkPolicyAssess1000 measures risk assessment alone.
func BenchmarkPolicyAssess1000(b *testing.B) {
	policy := agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModeSmart}
	calls := benchPolicyCalls()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for i := range calls {
			benchSinkString = policy.Assess(calls[i]).Reason
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(calls)), "ns/decision")
}

// BenchmarkPolicyDecide1000 measures full decisions across the modes. Smart is
// the default; smart+grants includes 50 standing approvals.
func BenchmarkPolicyDecide1000(b *testing.B) {
	calls := benchPolicyCalls()
	cases := []struct {
		name   string
		policy agent.Policy
	}{
		{name: "smart", policy: agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModeSmart}},
		{name: "smart-grants", policy: agent.Policy{
			Cwd: benchPolicyCwd, Mode: agent.ModeSmart, Grants: benchPolicyGrants(),
		}},
		{name: "manual", policy: agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModeNormal}},
		{name: "auto", policy: agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModeAuto}},
		{name: "plan", policy: agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModePlan}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				for i := range calls {
					decision := tc.policy.Decide(calls[i])
					benchSinkString = decision.Reason
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(calls)), "ns/decision")
		})
	}
}

// BenchmarkPolicyGrantMatch1000 isolates grant matching: 50 grants on every
// decision, of which two are relevant to the call mix.
func BenchmarkPolicyGrantMatch1000(b *testing.B) {
	policy := agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModeSmart, Grants: benchPolicyGrants()}
	calls := benchPolicyCalls()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for i := range calls {
			benchSinkBool = policy.Decide(calls[i]).Allowed()
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(calls)), "ns/decision")
}

// BenchmarkPolicyGrantFor1000 derives the scoped grant an "always allow"
// decision would create, including bash token analysis and path globs.
func BenchmarkPolicyGrantFor1000(b *testing.B) {
	policy := agent.Policy{Cwd: benchPolicyCwd, Mode: agent.ModeSmart}
	calls := benchPolicyCalls()[:100]
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for i := range calls {
			grant := policy.GrantFor(calls[i])
			benchSinkString = grant.Pattern
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(calls)), "ns/grant")
}
