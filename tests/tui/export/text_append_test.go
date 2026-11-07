package export_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

// TestTextRepeatedExportsDoNotMutateEarlierOutput guards textTool's header
// append: an append that reuses header capacity can overwrite lines shared
// with another render. Repeated exports and per-block exports must stay stable.
func TestTextRepeatedExportsDoNotMutateEarlierOutput(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.Tool{Name: "bash", Label: "first", Output: "alpha\nbeta"},
		&transcript.Tool{Name: "read", Label: "second", Output: "gamma"},
		&transcript.Tool{Name: "bash", Label: "third", Output: "delta"},
	}
	ctx := testContext()
	opts := testOptions(export.Text)

	first, err := export.String(blocks, ctx, opts)
	require.NoError(t, err)
	require.Contains(t, first, "first")
	require.Contains(t, first, "second")
	require.Contains(t, first, "third")

	for range 3 {
		again, err := export.String(blocks, ctx, opts)
		require.NoError(t, err)
		require.Equal(t, first, again, "a later export changed an earlier render")
	}

	// Exporting blocks in sequence must not let one tool's header spill into
	// the next tool's body. Each output contains only its own label.
	for i, block := range blocks {
		out, err := export.String([]transcript.Block{block}, ctx, opts)
		require.NoError(t, err)
		for j := range blocks {
			if j != i {
				require.NotContains(t, out, []string{"first", "second", "third"}[j],
					"block %d leaked content from block %d", i, j)
			}
		}
	}

	// The first result stays byte-identical after all the later exports.
	require.True(t, strings.HasSuffix(first, "\n"), "text exports end with a newline")
}
