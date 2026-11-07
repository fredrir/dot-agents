package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/fredrir/dot-agents/internal/config"
)

const (
	// probeTimeout bounds a model-list request and the minimal completion Check sends.
	probeTimeout = 10 * time.Second
	// probeBodyLimit keeps a misbehaving endpoint from streaming an unbounded body into memory.
	probeBodyLimit = 4 << 20
	// errorBodyLimit is how much of a failed response body an error carries.
	errorBodyLimit = 300
)

// HTTPError is a non-2xx answer from a provider endpoint. Check uses it to tell "this provider
// has no model list endpoint" (404/405) apart from authentication and server errors.
type HTTPError struct {
	Method     string
	URL        string
	StatusCode int
	Status     string
	Body       string
}

func (e *HTTPError) Error() string {
	message := fmt.Sprintf("%s %s: %s", e.Method, e.URL, e.Status)
	if e.Body != "" {
		message += ": " + e.Body
	}
	return message
}

// Probe lists the models an OpenAI-compatible provider exposes at GET {baseURL}/models.
//
// The base URL is used exactly as configured: a trailing slash is tolerated, and an existing
// /v1 path is preserved rather than added or removed. apiKey is sent as a bearer token when it
// is not empty; provider.Headers are applied last so a provider can override any header.
//
// modelID is optional context for error messages. Listing never depends on it; Check uses the
// returned ids to decide whether it needs to make a completion request.
func Probe(ctx context.Context, provider config.Provider, apiKey, modelID string) ([]string, error) {
	endpoint, err := endpointURL(provider.BaseURL, "models")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	authorize(req, apiKey, provider.Headers)
	req.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", endpoint, err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, probeBodyLimit))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", endpoint, err)
	}
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		return nil, responseError(req.Method, endpoint, res, data)
	}
	ids, err := decodeModels(data)
	if err != nil {
		if modelID != "" {
			return nil, fmt.Errorf("%s (for %s): %w", endpoint, modelID, err)
		}
		return nil, fmt.Errorf("%s: %w", endpoint, err)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// Check verifies that a provider, key and model work together.
//
// It first asks the provider for its model list. A listed model is accepted without spending a
// completion. When the model is not listed, or the provider has no list endpoint (404/405), a
// one-token, non-streaming request proves the endpoint, auth and model id. All other list
// failures (for example 401) are reported directly.
func Check(ctx context.Context, provider config.Provider, apiKey, modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return errors.New("model: id is required")
	}
	if _, err := endpointURL(provider.BaseURL, "models"); err != nil {
		return err
	}
	listed, err := Probe(ctx, provider, apiKey, modelID)
	var failure *HTTPError
	switch {
	case err == nil:
		if slices.Contains(listed, modelID) {
			return nil
		}
	case errors.As(err, &failure) && (failure.StatusCode == http.StatusNotFound || failure.StatusCode == http.StatusMethodNotAllowed):
		// The provider has no model list endpoint; the completion below is the real test.
	default:
		return fmt.Errorf("list models: %w", err)
	}
	if err := testCompletion(ctx, provider, apiKey, modelID); err != nil {
		return fmt.Errorf("test model %s: %w", modelID, err)
	}
	return nil
}

// testCompletion sends the smallest sensible non-streaming request for the provider's API.
func testCompletion(ctx context.Context, provider config.Provider, apiKey, modelID string) error {
	path := "chat/completions"
	body := map[string]any{
		"model":      modelID,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		"max_tokens": 1,
		"stream":     false,
	}
	if provider.API == config.APIResponses {
		path = "responses"
		body = map[string]any{
			"model":             modelID,
			"input":             "ping",
			"max_output_tokens": 1,
			"stream":            false,
		}
	}
	endpoint, err := endpointURL(provider.BaseURL, path)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	authorize(req, apiKey, provider.Headers)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", endpoint, err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(res.Body, probeBodyLimit))
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		return responseError(req.Method, endpoint, res, data)
	}
	return nil
}

func endpointURL(base, suffix string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", errors.New("base URL: required")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("base URL %q: must be an absolute http(s) URL", base)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("base URL %q: scheme must be http or https", base)
	}
	joined, err := url.JoinPath(base, suffix)
	if err != nil {
		return "", fmt.Errorf("base URL %q: %w", base, err)
	}
	return joined, nil
}

func authorize(req *http.Request, apiKey string, headers map[string]string) {
	if apiKey = strings.TrimSpace(apiKey); apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
}

func decodeModels(data []byte) ([]string, error) {
	root := gjson.ParseBytes(data)
	for _, path := range []string{"data", "models"} {
		field := root.Get(path)
		if !field.Exists() || !field.IsArray() {
			continue
		}
		ids := make([]string, 0, len(field.Array()))
		for _, item := range field.Array() {
			id := item.String()
			if item.IsObject() {
				id = item.Get("id").String()
			}
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		return ids, nil
	}
	return nil, errors.New("response did not contain a model list")
}

func responseError(method, endpoint string, res *http.Response, data []byte) *HTTPError {
	status := strings.TrimSpace(fmt.Sprintf("%d %s", res.StatusCode, http.StatusText(res.StatusCode)))
	return &HTTPError{
		Method: method, URL: endpoint, StatusCode: res.StatusCode, Status: status,
		Body: shortBody(data),
	}
}

// shortBody collapses whitespace and clips a response body for a one-line error.
func shortBody(data []byte) string {
	text := strings.Join(strings.Fields(string(data)), " ")
	runes := []rune(text)
	if len(runes) > errorBodyLimit {
		return string(runes[:errorBodyLimit]) + "…"
	}
	return text
}
