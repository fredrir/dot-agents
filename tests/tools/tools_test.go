package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

func find(t *testing.T, ws tools.Workspace, name string) tools.Tool {
	t.Helper()
	for _, tool := range tools.Core(ws) {
		if tool.Spec().Name == name {
			return tool
		}
	}
	t.Fatalf("tool %s not found", name)
	return nil
}

func run(t *testing.T, ws tools.Workspace, name string, args any) tools.Result {
	t.Helper()
	return runContext(t.Context(), t, ws, name, args)
}

func runContext(ctx context.Context, t *testing.T, ws tools.Workspace, name string, args any) tools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	return find(t, ws, name).Run(ctx, raw)
}

func files(t *testing.T, dir string, contents map[string]string) {
	t.Helper()
	for name, content := range contents {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
}

func TestCoreToolNames(t *testing.T) {
	core := tools.Core(tools.Workspace{})
	names := make([]string, 0, len(core))
	for _, tool := range core {
		names = append(names, tool.Spec().Name)
	}
	require.Equal(t, []string{"read", "write", "edit", "bash", "grep", "glob", "ls"}, names)
}

func TestSpecsMarkRequiredFields(t *testing.T) {
	required := map[string][]string{
		"read":  {"path"},
		"write": {"path", "content"},
		"edit":  {"path", "old_string", "new_string"},
		"bash":  {"command"},
		"grep":  {"pattern"},
		"glob":  {"pattern"},
		"ls":    nil,
	}
	for _, tool := range tools.Core(tools.Workspace{}) {
		spec := tool.Spec()
		require.NotEmpty(t, spec.Description, spec.Name)
		var schema struct {
			Type       string                     `json:"type"`
			Required   []string                   `json:"required"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		require.NoError(t, json.Unmarshal(spec.Parameters, &schema), spec.Name)
		require.Equal(t, "object", schema.Type, spec.Name)
		require.Equal(t, required[spec.Name], schema.Required, spec.Name)
	}
}

func TestLabels(t *testing.T) {
	ws := tools.Workspace{}
	cases := []struct {
		tool, args, want string
	}{
		{"read", `{"path":"a.go"}`, "a.go"},
		{"write", `{"path":"b.go","content":"x"}`, "b.go"},
		{"edit", `{"path":"c.go"}`, "c.go"},
		{"bash", `{"command":"  echo   hi \n ls"}`, "echo hi"},
		{"grep", `{"pattern":"foo"}`, "foo"},
		{"grep", `{"pattern":"foo","path":"src"}`, "foo in src"},
		{"glob", `{"pattern":"**/*.go","path":"internal"}`, "**/*.go in internal"},
		{"ls", `{}`, "."},
		{"ls", `{"path":"docs"}`, "docs"},
		{"read", `{"path":`, ""},
	}
	for _, c := range cases {
		require.Equal(t, c.want, find(t, ws, c.tool).Label(json.RawMessage(c.args)), c.args)
	}
}

func TestInvalidArgumentsFail(t *testing.T) {
	for _, tool := range tools.Core(tools.Workspace{Cwd: t.TempDir()}) {
		result := tool.Run(t.Context(), json.RawMessage(`{"path":1,"command":1,"pattern":1}`))
		require.True(t, result.IsError, tool.Spec().Name)
		require.Contains(t, result.Text, "invalid arguments", tool.Spec().Name)
	}
}
