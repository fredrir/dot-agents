package models_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/config"
	"github.com/fredrir/dot-agents/internal/models"
)

type seenRequest struct {
	Method string
	Path   string
	Auth   string
	Tenant string
	Accept string
	Body   string
}

type recorder struct {
	mu       sync.Mutex
	requests []seenRequest
}

func (r *recorder) record(req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, seenRequest{
		Method: req.Method, Path: req.URL.Path, Auth: req.Header.Get("Authorization"),
		Tenant: req.Header.Get("X-Tenant"), Accept: req.Header.Get("Accept"), Body: string(body),
	})
}

func (r *recorder) all() []seenRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]seenRequest(nil), r.requests...)
}

func validateProvider(baseURL string, api string) config.Provider {
	return config.Provider{
		API: api, BaseURL: baseURL,
		Headers: map[string]string{"X-Tenant": "acme"},
	}
}

func TestProbeListsSortedModelsAndSendsHeaders(t *testing.T) {
	var records recorder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		records.record(req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"zeta"},{"id":"alpha"},{"id":"zeta"},{"id":""},{"object":"model"}]}`)
	}))
	defer server.Close()

	ids, err := models.Probe(context.Background(), validateProvider(server.URL+"/v1/", config.APICompletions), "sk-test", "")
	require.NoError(t, err)
	require.Equal(t, []string{"alpha", "zeta"}, ids)

	seen := records.all()
	require.Len(t, seen, 1)
	require.Equal(t, http.MethodGet, seen[0].Method)
	require.Equal(t, "/v1/models", seen[0].Path)
	require.Equal(t, "Bearer sk-test", seen[0].Auth)
	require.Equal(t, "acme", seen[0].Tenant)
	require.Equal(t, "application/json", seen[0].Accept)
}

func TestProbeAcceptsModelsArrayShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"models":[{"id":"b"},{"id":"a"}]}`)
	}))
	defer server.Close()

	ids, err := models.Probe(context.Background(), validateProvider(server.URL, config.APIResponses), "", "")
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b"}, ids)
}

func TestProbeReportsAuthenticationFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer server.Close()

	_, err := models.Probe(context.Background(), validateProvider(server.URL, config.APICompletions), "bad", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "401")
	require.Contains(t, err.Error(), "Unauthorized")
	require.Contains(t, err.Error(), "invalid api key")
}

func TestProbeReportsConnectionErrorsAndTimeouts(t *testing.T) {
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()

	_, err := models.Probe(context.Background(), validateProvider(closedURL, config.APICompletions), "", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "connect to")

	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
	}))
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = models.Probe(ctx, validateProvider(slow.URL, config.APICompletions), "", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "connect to")
	require.Less(t, time.Since(started), 2*time.Second)
}

func TestProbeRejectsBadBaseURLs(t *testing.T) {
	for _, base := range []string{"", "ftp://example.test/v1", "example.test/v1", "://nope"} {
		_, err := models.Probe(context.Background(), config.Provider{BaseURL: base}, "", "")
		require.Error(t, err, base)
		require.Contains(t, err.Error(), "base URL")
	}
}

func TestCheckTrustsAListedModel(t *testing.T) {
	var records recorder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		records.record(req)
		if req.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"model-a"}]}`)
	}))
	defer server.Close()

	require.NoError(t, models.Check(context.Background(), validateProvider(server.URL+"/v1", config.APICompletions), "sk", "model-a"))
	require.Len(t, records.all(), 1, "a listed model needs no completion request")
}

func TestCheckTestsAnUnlistedModelWithCompletions(t *testing.T) {
	var records recorder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		records.record(req)
		switch req.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"other"}]}`)
		case "/v1/chat/completions":
			_, _ = io.WriteString(w, `{"id":"chatcmpl-1","choices":[]}`)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	require.NoError(t, models.Check(context.Background(), validateProvider(server.URL+"/v1", config.APICompletions), "sk", "model-a"))
	seen := records.all()
	require.Len(t, seen, 2)
	require.Equal(t, http.MethodPost, seen[1].Method)
	require.Equal(t, "/v1/chat/completions", seen[1].Path)
	require.Equal(t, "Bearer sk", seen[1].Auth)
	require.Equal(t, "acme", seen[1].Tenant)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(seen[1].Body), &body))
	require.Equal(t, "model-a", body["model"])
	require.EqualValues(t, 1, body["max_tokens"])
	require.Equal(t, false, body["stream"])
}

func TestCheckTestsAnUnlistedModelWithResponses(t *testing.T) {
	var records recorder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		records.record(req)
		switch req.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[]}`)
		case "/v1/responses":
			_, _ = io.WriteString(w, `{"id":"resp-1"}`)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	require.NoError(t, models.Check(context.Background(), validateProvider(server.URL+"/v1", config.APIResponses), "sk", "model-a"))
	seen := records.all()
	require.Len(t, seen, 2)
	require.Equal(t, "/v1/responses", seen[1].Path)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(seen[1].Body), &body))
	require.Equal(t, "model-a", body["model"])
	require.EqualValues(t, 1, body["max_output_tokens"])
	require.Equal(t, false, body["stream"])
}

func TestCheckFallsBackWhenTheModelListIsMissing(t *testing.T) {
	var records recorder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		records.record(req)
		switch req.URL.Path {
		case "/v1/models":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "no model endpoint")
		case "/v1/chat/completions":
			_, _ = io.WriteString(w, `{"id":"chatcmpl-1"}`)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	require.NoError(t, models.Check(context.Background(), validateProvider(server.URL+"/v1", config.APICompletions), "sk", "model-a"))
	require.Len(t, records.all(), 2)
}

func TestCheckDoesNotTestAfterAnAuthFailure(t *testing.T) {
	var records recorder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		records.record(req)
		if req.URL.Path == "/v1/models" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"message":"bad key"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"chatcmpl-1"}`)
	}))
	defer server.Close()

	err := models.Check(context.Background(), validateProvider(server.URL+"/v1", config.APICompletions), "bad", "model-a")
	require.ErrorContains(t, err, "401")
	require.ErrorContains(t, err, "bad key")
	require.Len(t, records.all(), 1, "a rejected key should not trigger another request")
}

func TestCheckReportsARejectedModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"other"}]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"message":"model not found"}}`)
	}))
	defer server.Close()

	err := models.Check(context.Background(), validateProvider(server.URL+"/v1", config.APICompletions), "sk", "model-a")
	require.ErrorContains(t, err, "test model model-a")
	require.ErrorContains(t, err, "404")
	require.ErrorContains(t, err, "model not found")
}

func TestCheckRequiresAModelAndBaseURL(t *testing.T) {
	err := models.Check(context.Background(), config.Provider{BaseURL: "https://example.test/v1"}, "", " ")
	require.ErrorContains(t, err, "model: id is required")

	err = models.Check(context.Background(), config.Provider{BaseURL: ""}, "", "model-a")
	require.ErrorContains(t, err, "base URL")
}

func TestProbeClipsLongErrorBodies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, strings.Repeat("x", 2000))
	}))
	defer server.Close()

	_, err := models.Probe(context.Background(), validateProvider(server.URL, config.APICompletions), "", "")
	require.Error(t, err)
	require.Less(t, len([]rune(err.Error())), 800)
}
