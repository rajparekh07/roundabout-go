package roundabout

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

type ChatGateway interface {
	Chat(context.Context, ChatRequest, string) (ChatResponse, error)
	StreamChat(context.Context, ChatRequest, string) (<-chan StreamChunk, <-chan error, error)
}

type EmbeddingGateway interface {
	Embeddings(context.Context, EmbeddingRequest, string) (EmbeddingResponse, error)
}

type AnthropicGateway interface {
	Messages(context.Context, AnthropicMessageRequest) (AnthropicMessageResponse, error)
	StreamMessages(context.Context, AnthropicMessageRequest) (<-chan AnthropicEvent, <-chan error, error)
	CountTokens(context.Context, AnthropicCountTokensRequest) (AnthropicCountTokensResponse, error)
}

type ProviderRegistry struct {
	config Config
	client HTTPClient
}

func NewProviderRegistry(config Config, client HTTPClient) ProviderRegistry {
	if client == nil {
		client = http.DefaultClient
	}
	return ProviderRegistry{config: config, client: client}
}

func (r ProviderRegistry) ChatGateway(provider string) (ChatGateway, error) {
	return r.adapter(provider)
}

func (r ProviderRegistry) EmbeddingGateway(provider string) (EmbeddingGateway, error) {
	settings, err := r.settings(provider)
	if err != nil {
		return nil, err
	}
	if !supportsEmbeddings(provider, settings.Protocol) {
		return nil, NewProxyError(fmt.Sprintf("Provider does not support embeddings: %s", provider), http.StatusBadRequest, "provider_unsupported_capability")
	}
	return r.adapter(provider)
}

func (r ProviderRegistry) AnthropicGateway(provider string) (AnthropicGateway, error) {
	settings, err := r.settings(provider)
	if err != nil {
		return nil, err
	}
	if !supportsAnthropicNative(settings.Protocol) {
		return nil, NewProxyError(fmt.Sprintf("Provider does not support Anthropic-native flows: %s", provider), http.StatusBadRequest, "provider_unsupported_capability")
	}
	return NewAnthropicAdapter(resolveBaseURL(provider, settings), settings.APIKey, r.client), nil
}

func (r ProviderRegistry) SupportsAnthropicNative(provider string) bool {
	settings, ok := r.config.Providers[provider]
	return ok && settings.Enabled && supportsAnthropicNative(settings.Protocol)
}

func (r ProviderRegistry) adapter(provider string) (*ProviderAdapter, error) {
	settings, err := r.settings(provider)
	if err != nil {
		return nil, err
	}
	switch settings.Protocol {
	case ProtocolAnthropic:
		return &ProviderAdapter{chat: NewAnthropicAdapter(resolveBaseURL(provider, settings), settings.APIKey, r.client)}, nil
	case ProtocolOpenAI:
		return &ProviderAdapter{chat: NewOpenAIAdapter(resolveBaseURL(provider, settings), settings.APIKey, r.client)}, nil
	default:
		return nil, NewProxyError(fmt.Sprintf("Unknown provider protocol for %s", provider), http.StatusBadRequest, "unknown_provider")
	}
}

func (r ProviderRegistry) settings(provider string) (ProviderSettings, error) {
	settings, ok := r.config.Providers[provider]
	if !ok || !settings.Enabled {
		return ProviderSettings{}, NewProxyError(fmt.Sprintf("Provider is not enabled: %s", provider), http.StatusBadRequest, "provider_disabled")
	}
	return settings, nil
}

type ProviderAdapter struct {
	chat interface{}
}

func (a *ProviderAdapter) Chat(ctx context.Context, request ChatRequest, model string) (ChatResponse, error) {
	return a.chat.(ChatGateway).Chat(ctx, request, model)
}

func (a *ProviderAdapter) StreamChat(ctx context.Context, request ChatRequest, model string) (<-chan StreamChunk, <-chan error, error) {
	return a.chat.(ChatGateway).StreamChat(ctx, request, model)
}

func (a *ProviderAdapter) Embeddings(ctx context.Context, request EmbeddingRequest, model string) (EmbeddingResponse, error) {
	embedding, ok := a.chat.(EmbeddingGateway)
	if !ok {
		return EmbeddingResponse{}, NewProxyError("Provider does not support embeddings", http.StatusBadRequest, "provider_unsupported_capability")
	}
	return embedding.Embeddings(ctx, request, model)
}

func supportsAnthropicNative(protocol ProviderProtocol) bool {
	return protocol == ProtocolAnthropic
}

func supportsEmbeddings(provider string, protocol ProviderProtocol) bool {
	if protocol != ProtocolOpenAI {
		return false
	}
	return true
}

func resolveBaseURL(provider string, settings ProviderSettings) string {
	if settings.BaseURL != "" {
		return strings.TrimRight(settings.BaseURL, "/")
	}
	switch provider {
	case "anthropic":
		return "https://api.anthropic.com/v1"
	case "openrouter":
		return "https://openrouter.ai/api/v1"
	default:
		return "https://api.openai.com/v1"
	}
}

type OpenAIAdapter struct {
	baseURL string
	apiKey  string
	client  HTTPClient
}

func NewOpenAIAdapter(baseURL, apiKey string, client HTTPClient) *OpenAIAdapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &OpenAIAdapter{baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey, client: client}
}

func (a *OpenAIAdapter) Chat(ctx context.Context, request ChatRequest, model string) (ChatResponse, error) {
	request.Model = model
	request.Stream = false
	var response ChatResponse
	if err := a.postJSON(ctx, "/chat/completions", request, &response); err != nil {
		return ChatResponse{}, err
	}
	return response, nil
}

func (a *OpenAIAdapter) StreamChat(ctx context.Context, request ChatRequest, model string) (<-chan StreamChunk, <-chan error, error) {
	request.Model = model
	request.Stream = true
	response, err := a.postStream(ctx, "/chat/completions", request)
	if err != nil {
		return nil, nil, err
	}
	events := make(chan StreamChunk)
	errs := make(chan error, 1)
	go func() {
		defer close(events)
		defer close(errs)
		defer response.Body.Close()
		err := parseSSE(response.Body, func(message sseMessage) bool {
			if message.Data == "" || message.Data == "[DONE]" {
				return false
			}
			var chunk StreamChunk
			if err := json.Unmarshal([]byte(message.Data), &chunk); err != nil {
				errs <- err
				return false
			}
			select {
			case events <- chunk:
				return true
			case <-ctx.Done():
				errs <- ctx.Err()
				return false
			}
		})
		if err != nil {
			errs <- err
		}
	}()
	return events, errs, nil
}

func (a *OpenAIAdapter) Embeddings(ctx context.Context, request EmbeddingRequest, model string) (EmbeddingResponse, error) {
	request.Model = model
	var response EmbeddingResponse
	if err := a.postJSON(ctx, "/embeddings", request, &response); err != nil {
		return EmbeddingResponse{}, err
	}
	return response, nil
}

func (a *OpenAIAdapter) postJSON(ctx context.Context, path string, payload interface{}, target interface{}) error {
	response, err := a.post(ctx, path, payload)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if err := ensureOK(response); err != nil {
		return err
	}
	return json.NewDecoder(response.Body).Decode(target)
}

func (a *OpenAIAdapter) postStream(ctx context.Context, path string, payload interface{}) (*http.Response, error) {
	response, err := a.post(ctx, path, payload)
	if err != nil {
		return nil, err
	}
	if err := ensureOK(response); err != nil {
		return nil, err
	}
	if response.Body == nil {
		return nil, providerError("Provider did not return a stream body", http.StatusBadGateway, "provider_stream_missing", true)
	}
	return response, nil
}

func (a *OpenAIAdapter) post(ctx context.Context, path string, payload interface{}) (*http.Response, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("authorization", "Bearer "+a.apiKey)
	return a.client.Do(req)
}

type AnthropicAdapter struct {
	baseURL string
	apiKey  string
	client  HTTPClient
}

func NewAnthropicAdapter(baseURL, apiKey string, client HTTPClient) *AnthropicAdapter {
	if client == nil {
		client = http.DefaultClient
	}
	return &AnthropicAdapter{baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey, client: client}
}

func (a *AnthropicAdapter) Chat(ctx context.Context, request ChatRequest, model string) (ChatResponse, error) {
	messageRequest := chatToAnthropicRequest(request, model, false)
	response, err := a.Messages(ctx, messageRequest)
	if err != nil {
		return ChatResponse{}, err
	}
	return anthropicToChatResponse(response, request.Model), nil
}

func (a *AnthropicAdapter) StreamChat(ctx context.Context, request ChatRequest, model string) (<-chan StreamChunk, <-chan error, error) {
	messageRequest := chatToAnthropicRequest(request, model, true)
	events, upstreamErrs, err := a.StreamMessages(ctx, messageRequest)
	if err != nil {
		return nil, nil, err
	}
	chunks := make(chan StreamChunk)
	errs := make(chan error, 1)
	go func() {
		defer close(chunks)
		defer close(errs)
		id := "chatcmpl-" + mustRandomID()
		created := time.Now().Unix()
		for event := range events {
			eventType, _ := event["type"].(string)
			switch eventType {
			case "content_block_delta":
				text := nestedString(event, "delta", "text")
				if text == "" {
					continue
				}
				chunks <- StreamChunk{
					ID:      id,
					Object:  "chat.completion.chunk",
					Created: created,
					Model:   request.Model,
					Choices: []StreamChoice{{
						Index:        0,
						Delta:        map[string]interface{}{"content": text},
						FinishReason: nil,
					}},
				}
			case "message_stop":
				stop := "stop"
				chunks <- StreamChunk{
					ID:      id,
					Object:  "chat.completion.chunk",
					Created: created,
					Model:   request.Model,
					Choices: []StreamChoice{{
						Index:        0,
						Delta:        map[string]interface{}{},
						FinishReason: &stop,
					}},
				}
				return
			}
		}
		if err := <-upstreamErrs; err != nil {
			errs <- err
		}
	}()
	return chunks, errs, nil
}

func (a *AnthropicAdapter) Messages(ctx context.Context, request AnthropicMessageRequest) (AnthropicMessageResponse, error) {
	var response AnthropicMessageResponse
	if err := a.postJSON(ctx, "/messages", request, &response); err != nil {
		return AnthropicMessageResponse{}, err
	}
	return response, nil
}

func (a *AnthropicAdapter) StreamMessages(ctx context.Context, request AnthropicMessageRequest) (<-chan AnthropicEvent, <-chan error, error) {
	request.Stream = true
	response, err := a.postStream(ctx, "/messages", request)
	if err != nil {
		return nil, nil, err
	}
	events := make(chan AnthropicEvent)
	errs := make(chan error, 1)
	go func() {
		defer close(events)
		defer close(errs)
		defer response.Body.Close()
		err := parseSSE(response.Body, func(message sseMessage) bool {
			if message.Data == "" {
				return true
			}
			event := AnthropicEvent{}
			if err := json.Unmarshal([]byte(message.Data), &event); err != nil {
				errs <- err
				return false
			}
			if message.Event != "" {
				event["type"] = message.Event
			}
			select {
			case events <- event:
				return true
			case <-ctx.Done():
				errs <- ctx.Err()
				return false
			}
		})
		if err != nil {
			errs <- err
		}
	}()
	return events, errs, nil
}

func (a *AnthropicAdapter) CountTokens(ctx context.Context, request AnthropicCountTokensRequest) (AnthropicCountTokensResponse, error) {
	var response AnthropicCountTokensResponse
	if err := a.postJSON(ctx, "/messages/count_tokens", request, &response); err != nil {
		return AnthropicCountTokensResponse{}, err
	}
	return response, nil
}

func (a *AnthropicAdapter) postJSON(ctx context.Context, path string, payload interface{}, target interface{}) error {
	response, err := a.post(ctx, path, payload)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if err := ensureOK(response); err != nil {
		return err
	}
	return json.NewDecoder(response.Body).Decode(target)
}

func (a *AnthropicAdapter) postStream(ctx context.Context, path string, payload interface{}) (*http.Response, error) {
	response, err := a.post(ctx, path, payload)
	if err != nil {
		return nil, err
	}
	if err := ensureOK(response); err != nil {
		return nil, err
	}
	if response.Body == nil {
		return nil, providerError("Provider did not return a stream body", http.StatusBadGateway, "provider_stream_missing", true)
	}
	return response, nil
}

func (a *AnthropicAdapter) post(ctx context.Context, path string, payload interface{}) (*http.Response, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("x-api-key", a.apiKey)
	return a.client.Do(req)
}

func decodeResponseBody(response *http.Response, target interface{}) error {
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}
