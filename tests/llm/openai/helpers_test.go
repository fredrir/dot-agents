package openai_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
)

type server struct {
	URL    string
	mu     sync.Mutex
	bodies [][]byte
}

func (s *server) body(t *testing.T) []byte {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.bodies, 1)
	return s.bodies[0]
}

func serve(t *testing.T, path string, handle func(w http.ResponseWriter, r *http.Request)) *server {
	t.Helper()
	s := &server{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.Path != path || r.Header.Get("Authorization") != "Bearer key" {
			http.Error(w, `{"error":{"message":"unexpected request"}}`, http.StatusNotFound)
			return
		}
		s.mu.Lock()
		s.bodies = append(s.bodies, body)
		s.mu.Unlock()
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func stream(t *testing.T, path string, frames ...string) *server {
	t.Helper()
	return serve(t, path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range frames {
			_, _ = io.WriteString(w, "data: "+frame+"\n\n")
		}
	})
}

func failing(t *testing.T, path string, status int, body string) *server {
	t.Helper()
	return serve(t, path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
}

// hanging sends frames, then holds the connection open until the client goes away.
func hanging(t *testing.T, path string, frames ...string) *server {
	t.Helper()
	return serve(t, path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range frames {
			_, _ = io.WriteString(w, "data: "+frame+"\n\n")
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
}

func collect(t *testing.T, provider llm.Provider, req llm.Request) []llm.Event {
	t.Helper()
	var events []llm.Event
	for event := range provider.Stream(t.Context(), req) {
		events = append(events, event)
	}
	requireDone(t, events)
	return events
}

func cancelAfterFirstDelta(t *testing.T, provider llm.Provider, req llm.Request) []llm.Event {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var events []llm.Event
	for event := range provider.Stream(ctx, req) {
		events = append(events, event)
		if event.Kind == llm.EventText {
			cancel()
		}
	}
	requireDone(t, events)
	return events
}

func requireDone(t *testing.T, events []llm.Event) {
	t.Helper()
	require.NotEmpty(t, events)
	require.Equal(t, llm.EventPayload, events[0].Kind)
	for _, event := range events[:len(events)-1] {
		require.NotEqual(t, llm.EventDone, event.Kind)
	}
	require.Equal(t, llm.EventDone, events[len(events)-1].Kind)
}

func final(events []llm.Event) llm.Message {
	return events[len(events)-1].Message
}

func deltas(events []llm.Event, kind llm.EventKind) []string {
	var out []string
	for _, event := range events {
		if event.Kind == kind {
			out = append(out, event.Delta)
		}
	}
	return out
}

func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal(body, &out))
	return out
}

var readTool = llm.ToolSpec{
	Name:        "read",
	Description: "Read a file",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
}
