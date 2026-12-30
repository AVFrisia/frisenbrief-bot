// Package llm improves converted LaTeX documents with an LLM: an
// OpenAI-compatible chat-completions endpoint receives the document and
// answers with the corrected text. The endpoint is talked to through
// the sashabaranov/go-openai SDK, whose client owns transport, JSON and
// error shapes. A failing endpoint is the caller's problem — the
// package only reports errors, the daemon decides to keep the original
// text.
package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/sashabaranov/go-openai"
)

// DefaultPrompt is the system prompt used when Config.Prompt is empty:
// it narrows the model to copy editing — spelling, grammar, punctuation
// and sentence flow — and keeps everything else as the author wrote it:
// the language, the jargon, the meaning, the tone and the formatting. A
// creative rewrite would betray the authors.
const DefaultPrompt = "You are a careful copy editor for newsletter articles written in LaTeX. " +
	"The output language must always match the input language. " +
	"Fix spelling, grammar and punctuation mistakes; sentence flow may be adjusted. " +
	"Keep the specific jargon and technical terms, the meaning and the tone exactly as they are. " +
	"Keep the LaTeX commands and the document structure intact; never add, remove or reorder content. " +
	"Preserve the original line breaks, indentation and spacing exactly; do not re-wrap or reformat the text. " +
	"Answer with the corrected LaTeX document only, without any commentary."

// DefaultTimeout bounds one chat-completions request. A hung inference
// server must not stall a mail indefinitely; the daemon keeps going with
// the original text when the request fails. Reasoning models make the
// duration of one request wildly unpredictable — identical requests
// through one endpoint took 20 s and over 4 minutes — so the bound is
// generous; the endpoint's own server-side limit fires first anyway.
const DefaultTimeout = 10 * time.Minute

// Config configures a Client.
type Config struct {
	// Endpoint is the base URL of an OpenAI-compatible server, e.g.
	// "https://api.openai.com/v1" or "http://localhost:11434/v1". A URL
	// that already ends in /chat/completions is accepted as-is.
	Endpoint string
	// Model is the model identifier the requests name.
	Model string
	// APIKey is sent as a bearer token when set; key-less local
	// endpoints ignore it.
	APIKey string
	// Prompt is the system prompt; empty selects DefaultPrompt.
	Prompt string
	// Timeout bounds one request; 0 selects DefaultTimeout.
	Timeout time.Duration
	// ReasoningEffort controls how much a reasoning model thinks before
	// it answers ("none", "low", "high", … — the supported values depend
	// on the endpoint and model). Empty sends nothing and leaves the
	// server default in place, which can be expensive: reasoning tokens
	// bill as output tokens and stretch the request duration.
	ReasoningEffort string
	// MaxTokens caps the completion at this many tokens, reasoning
	// tokens included where the endpoint counts them; 0 sends nothing
	// and leaves the server default in place.
	MaxTokens int
}

// Client talks to one OpenAI-compatible endpoint.
type Client struct {
	endpoint        string
	client          *openai.Client
	model           string
	prompt          string
	reasoningEffort string
	maxTokens       int
}

// New builds a client for cfg.
func New(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.Prompt == "" {
		cfg.Prompt = DefaultPrompt
	}
	config := openai.DefaultConfig(cfg.APIKey)
	config.BaseURL = baseURL(cfg.Endpoint)
	// The SDK's default HTTP client has no timeout: a hung inference
	// server must not stall a mail indefinitely.
	config.HTTPClient = &http.Client{Timeout: cfg.Timeout}
	return &Client{
		endpoint:        cfg.Endpoint,
		client:          openai.NewClientWithConfig(config),
		model:           cfg.Model,
		prompt:          cfg.Prompt,
		reasoningEffort: cfg.ReasoningEffort,
		maxTokens:       cfg.MaxTokens,
	}
}

// baseURL normalizes an endpoint to the base URL the SDK expects: the
// SDK appends /chat/completions itself, so a URL that already ends in
// the route is stripped down and a trailing slash is dropped.
func baseURL(endpoint string) string {
	endpoint = strings.TrimRight(endpoint, "/")
	return strings.TrimSuffix(endpoint, "/chat/completions")
}

// Improve asks the model to correct the LaTeX document and returns the
// corrected text. An error is returned when the endpoint cannot be
// reached, answers with anything but 200, or the answer is not a usable
// completion; the caller keeps the original document then.
func (c *Client) Improve(ctx context.Context, latex []byte) (string, error) {
	resp, err := c.client.CreateChatCompletion(ctx, openai.ChatCompletionRequest{
		Model: c.model,
		Messages: []openai.ChatCompletionMessage{
			{Role: openai.ChatMessageRoleSystem, Content: c.prompt},
			{Role: openai.ChatMessageRoleUser, Content: string(latex)},
		},
		// Both fields are omitempty in the SDK: an empty effort and a
		// zero cap leave the request exactly as before.
		ReasoningEffort: c.reasoningEffort,
		//nolint:staticcheck // SA1019: the pass targets third-party
		// OpenAI-compatible endpoints, which speak max_tokens;
		// MaxCompletionTokens is the OpenAI-specific newer name.
		MaxTokens: c.maxTokens,
	})
	if err != nil {
		return "", fmt.Errorf("the LLM request to %s failed: %w", c.endpoint, err)
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("the LLM endpoint returned no choices")
	}
	choice := resp.Choices[0]
	// "length" means the completion hit the token limit and
	// "content_filter" means the server withheld output: either way the
	// document would be incomplete, which must never be attached.
	if choice.FinishReason == openai.FinishReasonLength {
		return "", errors.New("the LLM answer was cut off at the token limit")
	}
	if choice.FinishReason == openai.FinishReasonContentFilter {
		return "", errors.New("the LLM endpoint withheld output (content filter)")
	}
	text := stripFences(choice.Message.Content)
	if text == "" {
		return "", errors.New("the LLM endpoint returned an empty answer")
	}
	// Some endpoints end a generation early but report a regular stop
	// instead of "length" — observed with a reasoning model that cut a
	// long document off mid-word. A copy edit never removes content, so
	// an answer much shorter than the document is treated as the
	// truncation it must be, and the original text is kept.
	if missing := len(latex) - len(text); missing > minTruncatedBytes && float64(missing)/float64(len(latex)) > maxAnswerShrink {
		return "", fmt.Errorf("the LLM answer is %.0f%% shorter than the document and looks truncated", 100*float64(missing)/float64(len(latex)))
	}
	return text, nil
}

// maxAnswerShrink is the share of length an accepted answer may fall
// short of the document by. Honest copy edits stay within a few percent
// (fixed typos shrink, the whitespace is preserved), while the observed
// truncation lost about 9% of the document. The threshold sits above
// the honest range and below the shortest truncation seen in practice.
const maxAnswerShrink = 0.05

// minTruncatedBytes keeps the ratio check away from short documents,
// where a five-percent deficit is a couple of bytes of noise: a
// truncation always loses at least a sentence.
const minTruncatedBytes = 200

// stripFences removes a markdown code fence some models wrap their
// answer in even when told not to, and the surrounding whitespace.
func stripFences(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	// Drop the fence line with its info string ("```latex").
	i := strings.IndexByte(s, '\n')
	if i < 0 {
		return "" // a lone fence, no content at all
	}
	s = s[i+1:]
	s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	return strings.TrimSpace(s)
}
