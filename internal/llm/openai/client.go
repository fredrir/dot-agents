package openai

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/tidwall/gjson"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/textsafe"
)

type Compat struct {
	ReasoningContent   bool
	EncryptedReasoning bool
	MaxTokens          bool
}

type Config struct {
	BaseURL string
	APIKey  string
	Headers map[string]string
	Compat  Compat
}

const (
	maxRetries = 3
	// maxErrorBodyBytes bounds how much of a provider's error response is read.
	// The body is untrusted and can be arbitrarily large.
	maxErrorBodyBytes = 4 << 20
	// maxErrorTextBytes bounds the error message carried in an llm.Message and
	// shown in the TUI, so a provider cannot fill the transcript or the state DB.
	maxErrorTextBytes = 8 << 10
)

var (
	errTruncated = errors.New("stream ended early")
	emptySchema  = json.RawMessage(`{"type":"object","properties":{}}`)
)

// options skips openai.NewClient so OPENAI_* environment variables never leak into a configured provider.
func options(cfg Config) []option.RequestOption {
	opts := []option.RequestOption{
		option.WithEnvironmentProduction(),
		option.WithAPIKey(cfg.APIKey),
		option.WithMaxRetries(maxRetries),
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	for key, value := range cfg.Headers {
		opts = append(opts, option.WithHeader(key, value))
	}
	return opts
}

type outcome struct {
	stop  llm.StopReason
	usage *llm.Usage
}

type opener[P, T any] func(context.Context, P, ...option.RequestOption) *ssestream.Stream[T]

func run[P interface{ MarshalJSON() ([]byte, error) }, T any](
	ctx context.Context, b *llm.Builder, open opener[P, T], params P, handle func(T) error, out *outcome,
) {
	body, err := params.MarshalJSON()
	if err != nil {
		b.Finish(llm.StopError, nil, err)
		return
	}
	b.Payload(body)
	if b.Stopped() {
		return
	}
	var res *http.Response
	stream := open(ctx, params, option.WithRequestBody("application/json", body), option.WithResponseInto(&res))
	err = drain(b, stream, handle)
	switch {
	case b.Stopped():
		return
	case err != nil && ctx.Err() != nil:
		err = ctx.Err()
	case err != nil && res != nil && res.StatusCode >= http.StatusBadRequest:
		err = httpFailure(res)
	case err == nil && out.stop == "":
		err = cmp.Or(ctx.Err(), errTruncated)
	}
	b.Finish(out.stop, out.usage, err)
}

func drain[T any](b *llm.Builder, stream *ssestream.Stream[T], handle func(T) error) error {
	defer func() { _ = stream.Close() }()
	for !b.Stopped() && stream.Next() {
		if err := handle(stream.Current()); err != nil {
			return err
		}
	}
	if streamErr, ok := errors.AsType[*ssestream.StreamError](stream.Err()); ok {
		return errors.New(failure(streamErr.Event.Data))
	}
	err := stream.Err()
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	// The SDK can include untrusted response text in transport errors.
	return errors.New(errorText(err.Error()))
}

func httpFailure(res *http.Response) error {
	status := strings.TrimSpace(fmt.Sprintf("%d %s", res.StatusCode, http.StatusText(res.StatusCode)))
	data, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBodyBytes))
	if message := failure(data); message != "" {
		return fmt.Errorf("%s: %s", status, message)
	}
	return errors.New(status)
}

func failure(data []byte) string {
	if len(data) > maxErrorBodyBytes {
		data = data[:maxErrorBodyBytes]
	}
	for _, path := range []string{"error.message", "error", "message", "detail"} {
		if value := gjson.GetBytes(data, path); value.Type == gjson.String && value.Str != "" {
			return errorText(value.Str)
		}
	}
	return errorText(strings.TrimSpace(string(data)))
}

// errorText clips untrusted provider text to maxErrorTextBytes before it is
// cleaned, then strips terminal escapes, collapses whitespace and clips again
// so sanitizing cannot grow the message past the bound.
func errorText(s string) string {
	if len(s) > maxErrorTextBytes {
		s = s[:maxErrorTextBytes]
	}
	s = textsafe.OneLine(s)
	if len(s) <= maxErrorTextBytes {
		return s
	}
	cut := maxErrorTextBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func usage(input, cached, written, output int64) *llm.Usage {
	return &llm.Usage{Input: input - cached - written, CacheRead: cached, CacheWrite: written, Output: output}
}

func reasoningOn(effort string) bool { return effort != "" && effort != "off" }

func schema(parameters json.RawMessage) json.RawMessage {
	if len(parameters) == 0 {
		return emptySchema
	}
	return parameters
}

func joined(parts []llm.Part, kind llm.PartKind) string {
	var texts []string
	for _, part := range parts {
		if part.Kind == kind && part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// hasImage reports whether parts carry an image the provider can serialize.
func hasImage(parts []llm.Part) bool {
	return slices.ContainsFunc(parts, func(part llm.Part) bool {
		return part.Kind == llm.PartImage && part.Text != ""
	})
}

func toolOutput(part llm.Part) string {
	if part.IsError {
		return "error: " + part.Text
	}
	return part.Text
}
