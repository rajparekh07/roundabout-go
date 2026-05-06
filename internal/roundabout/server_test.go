package roundabout

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServerRejectsInvalidTokens(t *testing.T) {
	app := NewServer(testConfig("https://provider.test"), nil, DebugLogger{})
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"smart","messages":[{"role":"user","content":"hi"}]}`))

	app.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", response.Code)
	}
}

func TestServerEmbeddingsRouteUsesAliasModel(t *testing.T) {
	var upstreamBody map[string]interface{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("authorization") != "Bearer sk-openai" {
			t.Fatalf("unexpected upstream auth: %s", r.Header.Get("authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&upstreamBody); err != nil {
			t.Fatal(err)
		}
		writeJSON(w, http.StatusOK, EmbeddingResponse{
			Object: "list",
			Data:   []EmbeddingData{{Object: "embedding", Index: 0, Embedding: []float64{0.1, 0.2}}},
			Model:  "text-embedding-3-small",
			Usage:  &Usage{PromptTokens: 5, TotalTokens: 5},
		})
	}))
	defer upstream.Close()

	app := NewServer(testConfig(upstream.URL+"/v1"), nil, DebugLogger{})
	response := httptest.NewRecorder()
	request := authedRequest(http.MethodPost, "/v1/embeddings", `{"model":"embed","input":"hello"}`)
	app.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	if upstreamBody["model"] != "text-embedding-3-small" {
		t.Fatalf("expected upstream model route, got %v", upstreamBody["model"])
	}
	var body EmbeddingResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Model != "embed" {
		t.Fatalf("expected alias model in response, got %s", body.Model)
	}
}

func TestServerAnthropicMessagesCanRouteToOpenAIProvider(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, ChatResponse{
			ID:      "chatcmpl_1",
			Object:  "chat.completion",
			Created: 1,
			Model:   "gpt-primary",
			Choices: []ChatChoice{{
				Index:        0,
				Message:      ChatMessage{Role: "assistant", Content: "hello alias"},
				FinishReason: stringPtr("stop"),
			}},
			Usage: &Usage{PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7},
		})
	}))
	defer upstream.Close()

	app := NewServer(testConfig(upstream.URL+"/v1"), nil, DebugLogger{})
	response := httptest.NewRecorder()
	request := authedRequest(http.MethodPost, "/v1/messages", `{"model":"smart","messages":[{"role":"user","content":"hi"}]}`)
	request.Header.Set("x-api-key", "rb_secret")
	app.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	var body AnthropicMessageResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Type != "message" || body.Content[0].Text != "hello alias" {
		t.Fatalf("unexpected body: %s", response.Body.String())
	}
}

func TestServerStreamsOpenAIChat(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1,"model":"gpt-primary","choices":[{"index":0,"delta":{"content":"hel"},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	app := NewServer(testConfig(upstream.URL+"/v1"), nil, DebugLogger{})
	response := httptest.NewRecorder()
	request := authedRequest(http.MethodPost, "/v1/chat/completions", `{"model":"smart","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	app.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "data:") || !strings.Contains(response.Body.String(), "[DONE]") {
		t.Fatalf("expected SSE output, got %s", response.Body.String())
	}
}

func TestServerFallsBackOnRetriableProviderFailure(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"error": map[string]interface{}{"message": "down"}})
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, ChatResponse{
			ID:      "chatcmpl_2",
			Object:  "chat.completion",
			Created: 1,
			Model:   "gpt-fallback",
			Choices: []ChatChoice{{
				Index:        0,
				Message:      ChatMessage{Role: "assistant", Content: "fallback"},
				FinishReason: stringPtr("stop"),
			}},
		})
	}))
	defer fallback.Close()

	config := testConfig(primary.URL + "/v1")
	config.Providers["fallback"] = ProviderSettings{Enabled: true, Protocol: ProtocolOpenAI, APIKey: "sk-fallback", BaseURL: fallback.URL + "/v1"}
	config.Models["smart"] = ModelRoute{
		Providers: []ModelProviderRoute{
			{Provider: "openai", Model: "gpt-primary"},
			{Provider: "fallback", Model: "gpt-fallback"},
		},
		Capabilities: []string{"chat"},
	}

	app := NewServer(config, nil, DebugLogger{})
	response := httptest.NewRecorder()
	request := authedRequest(http.MethodPost, "/v1/chat/completions", `{"model":"smart","messages":[{"role":"user","content":"hi"}]}`)
	app.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "fallback") {
		t.Fatalf("expected fallback response, got %s", response.Body.String())
	}
}

func authedRequest(method string, path string, body string) *http.Request {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	request.Header.Set("content-type", "application/json")
	request.Header.Set("authorization", "Bearer rb_secret")
	return request
}

func testConfig(openAIBaseURL string) Config {
	return Config{
		Daemon: DaemonConfig{Host: "127.0.0.1", Port: 4317},
		Providers: map[string]ProviderSettings{
			"openai": {
				Enabled:  true,
				Protocol: ProtocolOpenAI,
				APIKey:   "sk-openai",
				BaseURL:  openAIBaseURL,
			},
		},
		Models: map[string]ModelRoute{
			"smart": {
				Providers:    []ModelProviderRoute{{Provider: "openai", Model: "gpt-primary"}},
				Capabilities: []string{"chat"},
			},
			"embed": {
				Providers:    []ModelProviderRoute{{Provider: "openai", Model: "text-embedding-3-small"}},
				Capabilities: []string{"embeddings"},
			},
		},
		Tokens: map[string]ProjectToken{
			"app": {
				Token:     "rb_secret",
				CreatedAt: "2025-01-01T00:00:00Z",
				UpdatedAt: "2025-01-01T00:00:00Z",
			},
		},
	}
}

func stringPtr(value string) *string {
	return &value
}
