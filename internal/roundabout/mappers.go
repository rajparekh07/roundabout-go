package roundabout

import (
	"math"
	"net/http"
	"strings"
	"time"
)

func chatToAnthropicRequest(request ChatRequest, model string, stream bool) AnthropicMessageRequest {
	var system []string
	messages := make([]AnthropicMessage, 0, len(request.Messages))
	for _, message := range request.Messages {
		if message.Role == "system" {
			if message.Content != "" {
				system = append(system, message.Content)
			}
			continue
		}
		role := "user"
		if message.Role == "assistant" {
			role = "assistant"
		}
		messages = append(messages, AnthropicMessage{
			Role:    role,
			Content: message.Content,
		})
	}

	maxTokens := request.MaxTokens
	if maxTokens == nil {
		value := 1024
		maxTokens = &value
	}

	return AnthropicMessageRequest{
		Model:       model,
		Messages:    messages,
		System:      strings.Join(system, "\n\n"),
		MaxTokens:   maxTokens,
		Temperature: request.Temperature,
		TopP:        request.TopP,
		Stream:      stream,
	}
}

func anthropicToChatResponse(response AnthropicMessageResponse, requestedModel string) ChatResponse {
	content := make([]string, 0, len(response.Content))
	for _, part := range response.Content {
		content = append(content, part.Text)
	}
	finish := "stop"
	if response.StopReason != nil {
		finish = *response.StopReason
	}
	var usage *Usage
	if response.Usage != nil {
		usage = &Usage{
			PromptTokens:     response.Usage.InputTokens,
			CompletionTokens: response.Usage.OutputTokens,
			TotalTokens:      response.Usage.InputTokens + response.Usage.OutputTokens,
		}
	}
	return ChatResponse{
		ID:      response.ID,
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   requestedModel,
		Choices: []ChatChoice{{
			Index: 0,
			Message: ChatMessage{
				Role:    "assistant",
				Content: strings.Join(content, ""),
			},
			FinishReason: &finish,
		}},
		Usage: usage,
	}
}

func anthropicMessageToChatRequest(command AnthropicMessageRequest) ChatRequest {
	messages := make([]ChatMessage, 0, len(command.Messages)+1)
	if command.System != "" {
		messages = append(messages, ChatMessage{Role: "system", Content: command.System})
	}
	for _, message := range command.Messages {
		messages = append(messages, ChatMessage{
			Role:    message.Role,
			Content: anthropicContentText(message.Content),
		})
	}
	return ChatRequest{
		Model:       command.Model,
		Messages:    messages,
		Stream:      command.Stream,
		Temperature: command.Temperature,
		MaxTokens:   command.MaxTokens,
		TopP:        command.TopP,
	}
}

func openAIChatToAnthropicMessage(response ChatResponse, requestedModel string) AnthropicMessageResponse {
	text := ""
	stop := "stop"
	if len(response.Choices) > 0 {
		text = response.Choices[0].Message.Content
		if response.Choices[0].FinishReason != nil {
			stop = *response.Choices[0].FinishReason
		}
	}
	var usage *AnthropicUsage
	if response.Usage != nil {
		usage = &AnthropicUsage{
			InputTokens:  response.Usage.PromptTokens,
			OutputTokens: response.Usage.CompletionTokens,
		}
	}
	return AnthropicMessageResponse{
		ID:         response.ID,
		Type:       "message",
		Role:       "assistant",
		Model:      requestedModel,
		Content:    []AnthropicContentBlock{{Type: "text", Text: text}},
		StopReason: &stop,
		Usage:      usage,
	}
}

func completionToMessageCommand(command AnthropicCompletionRequest) AnthropicMessageRequest {
	return AnthropicMessageRequest{
		Model:       command.Model,
		MaxTokens:   command.MaxTokensToSample,
		Temperature: command.Temperature,
		TopP:        command.TopP,
		Stream:      command.Stream,
		Messages: []AnthropicMessage{{
			Role:    "user",
			Content: command.Prompt,
		}},
	}
}

func anthropicMessageToCompletion(response AnthropicMessageResponse, command AnthropicCompletionRequest) AnthropicCompletionResponse {
	parts := make([]string, 0, len(response.Content))
	for _, part := range response.Content {
		parts = append(parts, part.Text)
	}
	return AnthropicCompletionResponse{
		Type:       "completion",
		ID:         response.ID,
		Model:      command.Model,
		Completion: strings.Join(parts, ""),
		StopReason: response.StopReason,
	}
}

func openAIStreamToAnthropicEvents(chunks <-chan StreamChunk, errs <-chan error, requestedModel string) (<-chan AnthropicEvent, <-chan error) {
	events := make(chan AnthropicEvent)
	outErrs := make(chan error, 1)
	go func() {
		defer close(events)
		defer close(outErrs)
		started := false
		contentStarted := false
		outputTokens := 0
		for chunk := range chunks {
			if !started {
				started = true
				events <- AnthropicEvent{
					"type": "message_start",
					"message": map[string]interface{}{
						"id":          chunk.ID,
						"type":        "message",
						"role":        "assistant",
						"model":       requestedModel,
						"content":     []interface{}{},
						"stop_reason": nil,
					},
				}
			}
			content := chunkContent(chunk)
			if content != "" {
				if !contentStarted {
					contentStarted = true
					events <- AnthropicEvent{
						"type":  "content_block_start",
						"index": 0,
						"content_block": map[string]interface{}{
							"type": "text",
							"text": "",
						},
					}
				}
				outputTokens += estimateTextTokens(content)
				events <- AnthropicEvent{
					"type":  "content_block_delta",
					"index": 0,
					"delta": map[string]interface{}{
						"type": "text_delta",
						"text": content,
					},
				}
			}
			finish := chunkFinishReason(chunk)
			if finish != "" {
				if contentStarted {
					events <- AnthropicEvent{"type": "content_block_stop", "index": 0}
				}
				events <- AnthropicEvent{
					"type": "message_delta",
					"delta": map[string]interface{}{
						"stop_reason": finish,
					},
					"usage": map[string]interface{}{"output_tokens": outputTokens},
				}
				events <- AnthropicEvent{"type": "message_stop"}
			}
		}
		if err := <-errs; err != nil {
			outErrs <- err
		}
	}()
	return events, outErrs
}

func estimateTokenCount(command AnthropicCountTokensRequest) int {
	var parts []string
	if command.System != "" {
		parts = append(parts, command.System)
	}
	for _, message := range command.Messages {
		parts = append(parts, anthropicContentText(message.Content))
	}
	text := strings.TrimSpace(strings.Join(parts, " "))
	if text == "" {
		return 0
	}
	return int(math.Max(1, math.Ceil(float64(len(strings.Fields(text)))*1.3)))
}

func estimateTextTokens(text string) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	return int(math.Max(1, math.Ceil(float64(len(strings.Fields(text)))*1.3)))
}

func anthropicContentText(content interface{}) string {
	switch value := content.(type) {
	case string:
		return value
	case []AnthropicContentBlock:
		parts := make([]string, 0, len(value))
		for _, block := range value {
			if block.Type == "text" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "")
	case []interface{}:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			if block, ok := item.(map[string]interface{}); ok {
				if blockType, _ := block["type"].(string); blockType == "text" {
					if text, _ := block["text"].(string); text != "" {
						parts = append(parts, text)
					}
				}
			}
		}
		return strings.Join(parts, "")
	default:
		return ""
	}
}

func chunkContent(chunk StreamChunk) string {
	if len(chunk.Choices) == 0 {
		return ""
	}
	value, _ := chunk.Choices[0].Delta["content"].(string)
	return value
}

func chunkFinishReason(chunk StreamChunk) string {
	if len(chunk.Choices) == 0 || chunk.Choices[0].FinishReason == nil {
		return ""
	}
	return *chunk.Choices[0].FinishReason
}

func nestedString(event AnthropicEvent, key string, nested string) string {
	object, ok := event[key].(map[string]interface{})
	if !ok {
		return ""
	}
	value, _ := object[nested].(string)
	return value
}

func mustRandomID() string {
	id, err := randomHex(16)
	if err != nil {
		return "local"
	}
	return id
}

func badCapability(model string, capability string) *ProxyError {
	return NewProxyError("Model does not support "+capability+": "+model, http.StatusBadRequest, "unsupported_capability")
}
