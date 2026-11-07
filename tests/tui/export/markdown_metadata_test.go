package export_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tui/export"
	"github.com/fredrir/dot-agents/internal/tui/transcript"
)

func TestMarkdownEscapesMetadataNotProse(t *testing.T) {
	blocks := []transcript.Block{
		&transcript.Prose{Text: "<b>prose</b> & stays raw"},
		&transcript.Notice{Sender: "<b>lead</b>&", Text: "check <this>"},
		&transcript.Tool{
			Name:    "<img src=x onerror=alert(1)>",
			Label:   "a&b",
			Summary: "<b>exit</b> & 1",
			Output:  "<b>tool output</b> & raw",
		},
	}
	opts := testOptions(export.Markdown)
	opts.Title = "Review & <merge>"
	out, err := export.String(blocks, testContext(), opts)
	require.NoError(t, err)

	require.Contains(t, out, "# Review &amp; &lt;merge&gt;")
	require.Contains(t, out, "**&lt;img src=x onerror=alert(1)&gt;** a&amp;b — &lt;b&gt;exit&lt;/b&gt; &amp; 1")
	require.Contains(t, out, "> &lt;b&gt;lead&lt;/b&gt;&amp;: check <this>")
	require.Contains(t, out, "<b>prose</b> & stays raw", "prose is Markdown by design")
	require.Contains(t, out, "<b>tool output</b> & raw", "fenced tool output is not HTML")
	require.False(t, strings.Contains(out, "<img src=x onerror=alert(1)>"), "metadata must not open an HTML tag")
}
