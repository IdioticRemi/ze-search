// Package ai talks to an OpenAI-compatible API (OpenAI, OpenRouter, Ollama,
// llama.cpp, LiteLLM/CPA-style proxies…) and builds grounded answer prompts.
//
// The endpoint is intentionally configured by the owner, so this package uses
// its own HTTP client rather than internal/fetch. Prompts and answers are
// never logged.
package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Client is a minimal OpenAI-compatible client. BaseURL usually ends in /v1.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ErrStatus is returned for non-2xx upstream responses. Error() carries only
// the status code so it is always safe to log; Detail is the endpoint's own
// message (API key redacted, truncated) for showing to the owner in the UI.
type ErrStatus struct {
	Code   int
	Detail string
}

func (e *ErrStatus) Error() string { return fmt.Sprintf("AI endpoint returned HTTP %d", e.Code) }

// NewClient validates baseURL. timeout bounds the whole request including
// streaming; zero means 2 minutes.
func NewClient(baseURL, apiKey string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("invalid base URL %q (expected e.g. https://api.example.com/v1)", baseURL)
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	return &Client{
		baseURL: u.String(),
		apiKey:  apiKey,
		http:    &http.Client{Timeout: timeout},
	}, nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	req.Header.Set("User-Agent", "ze-search")
	return req, nil
}

func (c *Client) statusError(res *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	var e struct {
		Error any `json:"error"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil {
		switch v := e.Error.(type) {
		case string:
			msg = v
		case map[string]any:
			if m, ok := v["message"].(string); ok {
				msg = m
			}
		}
	}
	// Redact before truncating so a key straddling the cut can't leak.
	if c.apiKey != "" {
		msg = strings.ReplaceAll(msg, c.apiKey, "[redacted]")
	}
	msg = clip(oneLine(msg), 300)
	return &ErrStatus{Code: res.StatusCode, Detail: msg}
}

// Models lists model IDs (GET {base}/models), sorted.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, c.statusError(res)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		// Ollama's native /api/tags shape, for proxies that pass it through.
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("unexpected /models response: %w", err)
	}
	ids := make([]string, 0, len(out.Data)+len(out.Models))
	for _, m := range out.Data {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	for _, m := range out.Models {
		if m.Name != "" {
			ids = append(ids, m.Name)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// ChatOptions tunes a completion request.
type ChatOptions struct {
	Model       string
	MaxTokens   int
	Temperature float64
}

// Stream runs a streaming chat completion and calls onDelta for each text
// chunk. It returns when the stream ends, onDelta errors, or ctx is done.
func (c *Client) Stream(ctx context.Context, opts ChatOptions, msgs []Message, onDelta func(string) error) error {
	body := map[string]any{
		"model":       opts.Model,
		"messages":    msgs,
		"stream":      true,
		"temperature": opts.Temperature,
	}
	if opts.MaxTokens > 0 {
		body["max_tokens"] = opts.MaxTokens
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return c.statusError(res)
	}

	// Some servers ignore stream=true and answer with a single JSON body.
	if ct := res.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/json") {
		var full chatChunk
		if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&full); err != nil {
			return err
		}
		truncated := false
		for _, ch := range full.Choices {
			// A model can spend all its tokens on reasoning and write nothing.
			truncated = ch.FinishReason != nil && *ch.FinishReason == finishLength
			if t := ch.Message.Content; t != "" {
				if err := onDelta(t); err != nil {
					return err
				}
				break
			}
		}
		if truncated {
			return ErrTruncated
		}
		return nil
	}
	return readSSE(res.Body, onDelta)
}

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ErrIncomplete means the stream ended without a completion marker
// ([DONE] or a finish_reason), e.g. a proxy cut the connection cleanly.
var ErrIncomplete = errors.New("the AI response ended before it was complete")

// ErrUpstream is an error reported inside the stream by the endpoint. Its
// text is never surfaced verbatim (it may echo the prompt or credentials).
var ErrUpstream = errors.New("the AI endpoint reported an error")

// ErrTruncated means the model reached its token limit. All text there is has
// been passed on.
var ErrTruncated = errors.New("the AI response reached the token limit")

const finishLength = "length"

// readSSE parses an OpenAI-style server-sent event stream. It only returns
// nil when the stream explicitly completed.
func readSSE(r io.Reader, onDelta func(string) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	finished, truncated := false, false
	for sc.Scan() {
		line := sc.Text()
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue // comments, event names, keep-alives
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			if truncated {
				return ErrTruncated
			}
			return nil
		}
		if data == "" {
			continue
		}
		var chunk chatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue // tolerate vendor-specific non-JSON frames
		}
		if chunk.Error != nil {
			return ErrUpstream
		}
		for _, ch := range chunk.Choices {
			if t := ch.Delta.Content; t != "" {
				if err := onDelta(t); err != nil {
					return err
				}
			}
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				finished = true // some servers omit [DONE] after the final chunk
				truncated = *ch.FinishReason == finishLength
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if truncated {
		return ErrTruncated
	}
	if !finished {
		return ErrIncomplete
	}
	return nil
}
