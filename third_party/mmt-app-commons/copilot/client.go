// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package copilot is the operator copilot runtime shared by the
// railway OCC (railway GAP-OPS-002) and the public-safety PSAP /
// incident command: one LLM wire contract — the OpenAI-compatible
// POST /chat/completions every supported backend exposes (a local
// Ollama by default, an NVIDIA NIM by base-URL swap, a cloud provider
// by key), mirroring the BSS/OSS obs-ai copilot pattern — a corpus the
// product supplies, structured proposals, and the named-operator apply
// gate: nothing the copilot derives reaches a conformant service until
// an identified operator approves that exact proposal.
//
// The runtime never silently degrades: with no endpoint configured it
// reports "not deployed" and refuses to draft; with an endpoint that
// is unreachable it reports the error. There is no deterministic
// stand-in pretending to be the model.
package copilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Preset is a known backend shape. The base URL is the OpenAI-
// compatible root (…/v1); the model is the preset's default.
type Preset struct {
	BaseURL string
	Model   string
	Local   bool // no key needed
}

// Presets the runtime knows; "custom" is any OpenAI-compatible server
// (an NVIDIA NIM at http://nim:8000/v1, a vLLM, …) named by base URL.
var Presets = map[string]Preset{
	"ollama":    {BaseURL: "http://127.0.0.1:11434/v1", Model: "llama3.2", Local: true},
	"nim":       {BaseURL: "", Model: "meta/llama-3.1-8b-instruct", Local: true},
	"openai":    {BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini"},
	"anthropic": {BaseURL: "https://api.anthropic.com/v1", Model: "claude-opus-4-8"},
	"custom":    {BaseURL: "", Model: "", Local: true},
}

// ClientConfig selects and addresses a backend.
type ClientConfig struct {
	Provider string        // key of Presets; "" = not deployed
	BaseURL  string        // overrides the preset's (required for nim / custom)
	Model    string        // overrides the preset's
	APIKey   string        // cloud providers
	Timeout  time.Duration // per request; 0 = 90 s (a cold local model loads weights first)
	HTTP     *http.Client
}

// Client speaks the chat-completions contract.
type Client struct {
	cfg      ClientConfig
	provider string
	baseURL  string
	model    string
	local    bool
	http     *http.Client
}

// ErrNotDeployed is returned by every call when no provider is
// configured.
var ErrNotDeployed = errors.New("copilot: LLM not deployed (no provider configured)")

// NewClient resolves the configuration. A provider without a base URL
// or model is an error, not a guess.
func NewClient(c ClientConfig) (*Client, error) {
	if c.Provider == "" {
		return nil, ErrNotDeployed
	}
	p, ok := Presets[strings.ToLower(c.Provider)]
	if !ok {
		return nil, fmt.Errorf("copilot: unknown provider %q", c.Provider)
	}
	base := c.BaseURL
	if base == "" {
		base = p.BaseURL
	}
	model := c.Model
	if model == "" {
		model = p.Model
	}
	if base == "" {
		return nil, fmt.Errorf("copilot: provider %s needs a base URL", c.Provider)
	}
	if model == "" {
		return nil, fmt.Errorf("copilot: provider %s needs a model", c.Provider)
	}
	if !p.Local && c.APIKey == "" {
		return nil, fmt.Errorf("copilot: provider %s needs an API key", c.Provider)
	}
	if c.Timeout <= 0 {
		c.Timeout = 90 * time.Second
	}
	h := c.HTTP
	if h == nil {
		h = &http.Client{Timeout: c.Timeout}
	}
	return &Client{cfg: c, provider: strings.ToLower(c.Provider), baseURL: strings.TrimRight(base, "/"), model: model, local: p.Local, http: h}, nil
}

// Message is one chat turn.
type Message struct {
	Role    string `json:"role"` // system | user | assistant
	Content string `json:"content"`
}

// Options tune one completion.
type Options struct {
	JSON        bool    // ask for a JSON object (response_format json_object)
	Temperature float64 // default 0.1
	MaxTokens   int
}

// Completion is the answer with its accounting.
type Completion struct {
	Content      string `json:"content"`
	Model        string `json:"model"`
	PromptTokens int    `json:"prompt_tokens"`
	OutputTokens int    `json:"output_tokens"`
	LatencyMs    int64  `json:"latency_ms"`
}

// Chat runs one completion (POST {base}/chat/completions).
func (c *Client) Chat(ctx context.Context, messages []Message, o Options) (*Completion, error) {
	body := map[string]any{"model": c.model, "messages": messages, "stream": false, "temperature": 0.1}
	if o.Temperature > 0 {
		body["temperature"] = o.Temperature
	}
	if o.MaxTokens > 0 {
		body["max_tokens"] = o.MaxTokens
	}
	if o.JSON {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("copilot: %s unreachable: %w", c.baseURL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("copilot: %s returned %d: %s", c.baseURL, resp.StatusCode, truncate(string(data), 300))
	}
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &out); err != nil || len(out.Choices) == 0 {
		return nil, fmt.Errorf("copilot: %s answered without a choice: %s", c.baseURL, truncate(string(data), 300))
	}
	model := out.Model
	if model == "" {
		model = c.model
	}
	return &Completion{Content: out.Choices[0].Message.Content, Model: model, PromptTokens: out.Usage.Prompt, OutputTokens: out.Usage.Completion, LatencyMs: time.Since(start).Milliseconds()}, nil
}

// Describe is the /status view of the client.
func (c *Client) Describe() map[string]any {
	return map[string]any{"provider": c.provider, "base_url": c.baseURL, "model": c.model, "local": c.local, "keyed": c.cfg.APIKey != ""}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
