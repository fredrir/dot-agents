package openai_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/llm/openai"
)

// TestHTTPFailureSanitizesProviderText covers a provider that reflects a
// terminal escape or a clipboard OSC sequence in its error body. The message
// ends up in the transcript and the state database, so it must not carry
// control bytes.
func TestHTTPFailureSanitizesProviderText(t *testing.T) {
	body := `{"error":{"message":"bad \u001b]52;c;SGVsbG8=\u0007 and \u001bPq#0;2;0;0;0\u001b\\ sixel"}}`
	srv := failing(t, responsesPath, http.StatusBadRequest, body)
	message := final(collect(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest()))

	require.Equal(t, llm.StopError, message.StopReason)
	require.Equal(t, "400 Bad Request: bad and sixel", message.Error)
	require.NotContains(t, message.Error, "\x1b")
	require.NotContains(t, message.Error, "\x07")
	require.True(t, utf8.ValidString(message.Error))
}

// TestHTTPFailureCapsHugeBody ensures a multi-megabyte error page cannot
// allocate or persist without bound. The service reads at most 4 MiB and the
// returned text is clipped to roughly 8 KiB.
func TestHTTPFailureCapsHugeBody(t *testing.T) {
	body, err := json.Marshal(map[string]any{
		"error": map[string]any{"message": strings.Repeat("A", 5<<20)},
	})
	require.NoError(t, err)
	require.Greater(t, len(body), 4<<20)

	srv := serve(t, responsesPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write(body)
	})
	message := final(collect(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest()))

	require.Equal(t, llm.StopError, message.StopReason)
	require.Less(t, len(message.Error), 9<<10, "error text must be clipped")
	require.True(t, strings.HasPrefix(message.Error, "502 Bad Gateway:"))
	require.True(t, utf8.ValidString(message.Error))
}

func TestStreamFailureSanitizesProviderText(t *testing.T) {
	srv := stream(t, responsesPath,
		`{"type":"error","code":"overloaded","message":"\u001b]0;pwned\u0007overloaded"}`,
	)
	message := final(collect(t, responsesProvider(srv.URL, openai.Compat{}), responsesRequest()))

	require.Equal(t, llm.StopError, message.StopReason)
	require.Equal(t, "overloaded", message.Error)
	require.NotContains(t, message.Error, "\x1b")
	require.NotContains(t, message.Error, "\x07")
}
