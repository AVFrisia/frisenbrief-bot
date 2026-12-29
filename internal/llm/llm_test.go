package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sashabaranov/go-openai"
)

// capture records what the fake endpoint received and answers with a
// canned chat completion.
type capture struct {
	path          string
	method        string
	contentType   string
	authorization string
	body          openai.ChatCompletionRequest
	response      string
	status        int
}

// serve runs a fake OpenAI-compatible endpoint around fn.
func serve(t *testing.T, c *capture, fn func(client *Client)) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path = r.URL.Path
		c.method = r.Method
		c.contentType = r.Header.Get("Content-Type")
		c.authorization = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&c.body); err != nil {
			t.Errorf("the fake endpoint could not decode the request: %v", err)
		}
		w.WriteHeader(c.status)
		_, _ = w.Write([]byte(c.response))
	}))
	defer server.Close()

	client := New(Config{
		Endpoint: server.URL + "/v1",
		Model:    "test-model",
		APIKey:   "geheim",
		Prompt:   "Fix the text.",
		Timeout:  5 * time.Second,
	})
	fn(client)
}

// completion builds a successful chat-completions answer.
func completion(text string) string {
	answer := openai.ChatCompletionResponse{Choices: []openai.ChatCompletionChoice{{
		FinishReason: openai.FinishReasonStop,
		Message:      openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: text},
	}}}
	raw, _ := json.Marshal(answer)
	return string(raw)
}

// TestImproveSendsTheDocument checks the request the endpoint sees: the
// document as the user message, the system prompt in front, the model
// and the bearer key set.
func TestImproveSendsTheDocument(t *testing.T) {
	c := &capture{response: completion("korrigiert"), status: http.StatusOK}
	serve(t, c, func(client *Client) {
		got, err := client.Improve(context.Background(), []byte("document"))
		if err != nil {
			t.Fatalf("Improve: %v", err)
		}
		if got != "korrigiert" {
			t.Errorf("Improve = %q, want the corrected text", got)
		}
	})

	if c.method != http.MethodPost || !strings.HasSuffix(c.path, "/v1/chat/completions") {
		t.Errorf("request = %s %s, want a POST to the chat-completions route", c.method, c.path)
	}
	if c.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want JSON", c.contentType)
	}
	if c.authorization != "Bearer geheim" {
		t.Errorf("Authorization = %q, want the API key as a bearer token", c.authorization)
	}
	if c.body.Model != "test-model" {
		t.Errorf("model = %q, want the configured model", c.body.Model)
	}
	if len(c.body.Messages) != 2 {
		t.Fatalf("%d messages, want system prompt and document", len(c.body.Messages))
	}
	if c.body.Messages[0].Role != openai.ChatMessageRoleSystem || c.body.Messages[0].Content != "Fix the text." {
		t.Errorf("system message = %+v, want the configured prompt", c.body.Messages[0])
	}
	if c.body.Messages[1].Role != openai.ChatMessageRoleUser || c.body.Messages[1].Content != "document" {
		t.Errorf("user message = %+v, want the document", c.body.Messages[1])
	}
}

// TestImproveUsesTheDefaultPrompt checks that an empty prompt selects
// the built-in one instead of sending nothing, and that a key-less
// local endpoint is not bothered with an auth header.
func TestImproveUsesTheDefaultPrompt(t *testing.T) {
	c := &capture{response: completion("x"), status: http.StatusOK}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.authorization = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&c.body); err != nil {
			t.Errorf("the fake endpoint could not decode the request: %v", err)
		}
		_, _ = w.Write([]byte(c.response))
	}))
	defer server.Close()

	client := New(Config{Endpoint: server.URL, Model: "m"})
	if _, err := client.Improve(context.Background(), []byte("x")); err != nil {
		t.Fatalf("Improve: %v", err)
	}
	if len(c.body.Messages) != 2 || c.body.Messages[0].Content != DefaultPrompt {
		t.Errorf("system message = %+v, want the default prompt first", c.body.Messages)
	}
	if c.authorization != "" {
		t.Errorf("Authorization = %q, want no header for an empty API key", c.authorization)
	}
}

// TestImproveRejectsFailures checks the answers that must become errors,
// so the daemon keeps the original document instead of attaching junk.
func TestImproveRejectsFailures(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		response string
		want     string
	}{
		{name: "server error", status: http.StatusInternalServerError, response: "boom", want: "500"},
		{name: "truncated answer", status: http.StatusOK, want: "token limit",
			response: `{"choices":[{"finish_reason":"length","message":{"content":"halbe"}}]}`},
		{name: "filtered answer", status: http.StatusOK, want: "content filter",
			response: `{"choices":[{"finish_reason":"content_filter","message":{"content":"teilweis"}}]}`},
		{name: "no choices", status: http.StatusOK, want: "no choices",
			response: `{"choices":[]}`},
		{name: "empty answer", status: http.StatusOK, want: "empty",
			response: `{"choices":[{"finish_reason":"stop","message":{"content":"  "}}]}`},
		{name: "not JSON", status: http.StatusOK, want: "invalid character",
			response: `<html>kein JSON</html>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &capture{status: tt.status, response: tt.response}
			serve(t, c, func(client *Client) {
				_, err := client.Improve(context.Background(), []byte("document"))
				if err == nil {
					t.Fatal("Improve succeeded, want an error")
				}
				if !strings.Contains(err.Error(), tt.want) {
					t.Errorf("error = %q, want it to mention %q", err, tt.want)
				}
			})
		})
	}
}

// TestImproveStripsFences checks that a model answering with a markdown
// code fence still yields the bare document.
func TestImproveStripsFences(t *testing.T) {
	c := &capture{status: http.StatusOK, response: completion("```latex\n\\section{X}\n```")}
	serve(t, c, func(client *Client) {
		got, err := client.Improve(context.Background(), []byte("x"))
		if err != nil {
			t.Fatalf("Improve: %v", err)
		}
		if got != "\\section{X}" {
			t.Errorf("Improve = %q, want the fenced body without the fence", got)
		}
	})
}

// TestImproveTimesOut checks that a hung endpoint fails instead of
// stalling the mail forever.
func TestImproveTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(completion("spät")))
	}))
	defer server.Close()

	client := New(Config{Endpoint: server.URL, Model: "m", Timeout: 20 * time.Millisecond})
	if _, err := client.Improve(context.Background(), []byte("x")); err == nil {
		t.Error("Improve succeeded despite the timeout")
	}
}

// TestBaseURL checks the endpoint normalization: the SDK appends the
// chat-completions route itself, so a base URL is kept as-is (minus a
// trailing slash) and a full route is stripped back down.
func TestBaseURL(t *testing.T) {
	tests := []struct{ endpoint, want string }{
		{"https://api.openai.com/v1", "https://api.openai.com/v1"},
		{"https://api.openai.com/v1/", "https://api.openai.com/v1"},
		{"http://localhost:11434/v1", "http://localhost:11434/v1"},
		{"https://llm.example.org/v1/chat/completions", "https://llm.example.org/v1"},
	}
	for _, tt := range tests {
		if got := baseURL(tt.endpoint); got != tt.want {
			t.Errorf("baseURL(%q) = %q, want %q", tt.endpoint, got, tt.want)
		}
	}
}

// TestStripFences pins the fence handling for answers with and without
// an info string and without any fence at all.
func TestStripFences(t *testing.T) {
	tests := []struct{ in, want string }{
		{"text", "text"},
		{"  text  ", "text"},
		{"```latex\ntext\n```", "text"},
		{"```\ntext\n```", "text"},
		{"```latex\ntext", "text"}, // a truncated fence still yields the body
		{"```", ""},
	}
	for _, tt := range tests {
		if got := stripFences(tt.in); got != tt.want {
			t.Errorf("stripFences(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
