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
	probeTimeout = 10 * time.Second
	probeBodyLimit = 4 << 20
	errorBodyLimit = 300
)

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
	default:
		return fmt.Errorf("list models: %w", err)
	}
	if err := testCompletion(ctx, provider, apiKey, modelID); err != nil {
		return fmt.Errorf("test model %s: %w", modelID, err)
	}
	return nil
}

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

func shortBody(data []byte) string {
	text := strings.Join(strings.Fields(string(data)), " ")
	runes := []rune(text)
	if len(runes) > errorBodyLimit {
		return string(runes[:errorBodyLimit]) + "…"
	}
	return text
}
