package roundabout

import (
	"context"
	"fmt"
	"net/http"
)

type Service struct {
	config    Config
	providers ProviderRegistry
}

func NewService(config Config, client HTTPClient) *Service {
	return &Service{
		config:    config,
		providers: NewProviderRegistry(config, client),
	}
}

func (s *Service) Chat(ctx context.Context, command ChatRequest) (ChatResponse, error) {
	targets, err := s.resolveRequired(command.Model, "chat")
	if err != nil {
		return ChatResponse{}, err
	}
	return fallback(targets, func(target RouteTarget) (ChatResponse, error) {
		gateway, err := s.providers.ChatGateway(target.Provider)
		if err != nil {
			return ChatResponse{}, err
		}
		response, err := gateway.Chat(ctx, command, target.Model)
		if err != nil {
			return ChatResponse{}, err
		}
		response.Model = command.Model
		return response, nil
	})
}

func (s *Service) StreamChat(ctx context.Context, command ChatRequest) (<-chan StreamChunk, <-chan error, error) {
	targets, err := s.resolveRequired(command.Model, "chat")
	if err != nil {
		return nil, nil, err
	}
	return fallbackStream(targets, func(target RouteTarget) (<-chan StreamChunk, <-chan error, error) {
		gateway, err := s.providers.ChatGateway(target.Provider)
		if err != nil {
			return nil, nil, err
		}
		chunks, errs, err := gateway.StreamChat(ctx, command, target.Model)
		if err != nil {
			return nil, nil, err
		}
		return aliasOpenAIStream(chunks, errs, command.Model), errs, nil
	})
}

func (s *Service) Embeddings(ctx context.Context, command EmbeddingRequest) (EmbeddingResponse, error) {
	targets, err := s.resolveRequired(command.Model, "embeddings")
	if err != nil {
		return EmbeddingResponse{}, err
	}
	return fallback(targets, func(target RouteTarget) (EmbeddingResponse, error) {
		gateway, err := s.providers.EmbeddingGateway(target.Provider)
		if err != nil {
			return EmbeddingResponse{}, err
		}
		response, err := gateway.Embeddings(ctx, command, target.Model)
		if err != nil {
			return EmbeddingResponse{}, err
		}
		response.Model = command.Model
		return response, nil
	})
}

func (s *Service) Messages(ctx context.Context, command AnthropicMessageRequest) (AnthropicMessageResponse, error) {
	targets, err := s.resolveRequired(command.Model, "chat")
	if err != nil {
		return AnthropicMessageResponse{}, err
	}
	return fallback(targets, func(target RouteTarget) (AnthropicMessageResponse, error) {
		if s.providers.SupportsAnthropicNative(target.Provider) {
			gateway, err := s.providers.AnthropicGateway(target.Provider)
			if err != nil {
				return AnthropicMessageResponse{}, err
			}
			request := command
			request.Model = target.Model
			return gateway.Messages(ctx, request)
		}
		gateway, err := s.providers.ChatGateway(target.Provider)
		if err != nil {
			return AnthropicMessageResponse{}, err
		}
		response, err := gateway.Chat(ctx, anthropicMessageToChatRequest(command), target.Model)
		if err != nil {
			return AnthropicMessageResponse{}, err
		}
		return openAIChatToAnthropicMessage(response, command.Model), nil
	})
}

func (s *Service) StreamMessages(ctx context.Context, command AnthropicMessageRequest) (<-chan AnthropicEvent, <-chan error, error) {
	targets, err := s.resolveRequired(command.Model, "chat")
	if err != nil {
		return nil, nil, err
	}
	return fallbackStream(targets, func(target RouteTarget) (<-chan AnthropicEvent, <-chan error, error) {
		if s.providers.SupportsAnthropicNative(target.Provider) {
			gateway, err := s.providers.AnthropicGateway(target.Provider)
			if err != nil {
				return nil, nil, err
			}
			request := command
			request.Model = target.Model
			request.Stream = true
			return gateway.StreamMessages(ctx, request)
		}
		gateway, err := s.providers.ChatGateway(target.Provider)
		if err != nil {
			return nil, nil, err
		}
		openAICommand := anthropicMessageToChatRequest(command)
		openAICommand.Stream = true
		chunks, errs, err := gateway.StreamChat(ctx, openAICommand, target.Model)
		if err != nil {
			return nil, nil, err
		}
		events, eventErrs := openAIStreamToAnthropicEvents(chunks, errs, command.Model)
		return events, eventErrs, nil
	})
}

func (s *Service) Complete(ctx context.Context, command AnthropicCompletionRequest) (AnthropicCompletionResponse, error) {
	response, err := s.Messages(ctx, completionToMessageCommand(command))
	if err != nil {
		return AnthropicCompletionResponse{}, err
	}
	return anthropicMessageToCompletion(response, command), nil
}

func (s *Service) StreamComplete(ctx context.Context, command AnthropicCompletionRequest) (<-chan AnthropicEvent, <-chan error, error) {
	messageCommand := completionToMessageCommand(command)
	messageCommand.Stream = true
	events, errs, err := s.StreamMessages(ctx, messageCommand)
	if err != nil {
		return nil, nil, err
	}
	out := make(chan AnthropicEvent)
	outErrs := make(chan error, 1)
	go func() {
		defer close(out)
		defer close(outErrs)
		for event := range events {
			eventType, _ := event["type"].(string)
			switch eventType {
			case "content_block_delta":
				out <- AnthropicEvent{
					"type":        "completion",
					"completion":  nestedString(event, "delta", "text"),
					"stop_reason": nil,
					"model":       command.Model,
				}
			case "message_delta":
				out <- AnthropicEvent{
					"type":        "completion",
					"completion":  "",
					"stop_reason": nestedString(event, "delta", "stop_reason"),
					"model":       command.Model,
				}
			}
		}
		if err := <-errs; err != nil {
			outErrs <- err
		}
	}()
	return out, outErrs, nil
}

func (s *Service) CountTokens(ctx context.Context, command AnthropicCountTokensRequest) (AnthropicCountTokensResponse, error) {
	targets, err := s.resolveRequired(command.Model, "chat")
	if err != nil {
		return AnthropicCountTokensResponse{}, err
	}
	first := targets[0]
	if s.providers.SupportsAnthropicNative(first.Provider) {
		gateway, err := s.providers.AnthropicGateway(first.Provider)
		if err != nil {
			return AnthropicCountTokensResponse{}, err
		}
		request := command
		request.Model = first.Model
		return gateway.CountTokens(ctx, request)
	}
	return AnthropicCountTokensResponse{InputTokens: estimateTokenCount(command)}, nil
}

func (s *Service) resolveRequired(modelKey string, capability string) ([]RouteTarget, error) {
	route, ok := s.config.Models[modelKey]
	if !ok {
		return nil, NewProxyError("Unknown model: "+modelKey, http.StatusNotFound, "unknown_model")
	}
	if !hasCapability(route, capability) {
		return nil, badCapability(modelKey, capability)
	}
	targets := make([]RouteTarget, 0, len(route.Providers))
	for _, provider := range route.Providers {
		model := provider.Model
		if model == "" {
			model = modelKey
		}
		targets = append(targets, RouteTarget{Provider: provider.Provider, Model: model})
	}
	return targets, nil
}

func hasCapability(route ModelRoute, capability string) bool {
	for _, current := range route.Capabilities {
		if current == capability {
			return true
		}
	}
	return false
}

func fallback[T any](targets []RouteTarget, fn func(RouteTarget) (T, error)) (T, error) {
	var zero T
	var last error
	for _, target := range targets {
		value, err := fn(target)
		if err == nil {
			return value, nil
		}
		last = err
		if !isRetriable(err) {
			return zero, err
		}
	}
	if last != nil {
		return zero, last
	}
	return zero, providerError("All providers failed", http.StatusBadGateway, "all_targets_failed", true)
}

func fallbackStream[T any](targets []RouteTarget, fn func(RouteTarget) (<-chan T, <-chan error, error)) (<-chan T, <-chan error, error) {
	var last error
	for _, target := range targets {
		values, errs, err := fn(target)
		if err == nil {
			return values, errs, nil
		}
		last = err
		if !isRetriable(err) {
			return nil, nil, err
		}
	}
	if last != nil {
		return nil, nil, last
	}
	return nil, nil, providerError("All providers failed", http.StatusBadGateway, "all_targets_failed", true)
}

func aliasOpenAIStream(chunks <-chan StreamChunk, errs <-chan error, model string) <-chan StreamChunk {
	out := make(chan StreamChunk)
	go func() {
		defer close(out)
		for chunk := range chunks {
			chunk.Model = model
			out <- chunk
		}
	}()
	_ = errs
	return out
}

func HealthURL(config Config) string {
	return DaemonURL(config) + "/healthz"
}

func DaemonURL(config Config) string {
	return fmt.Sprintf("http://%s:%d", config.Daemon.Host, config.Daemon.Port)
}
