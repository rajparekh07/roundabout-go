package roundabout

import "encoding/json"

type ProviderProtocol string

const (
	ProtocolOpenAI    ProviderProtocol = "openai"
	ProtocolAnthropic ProviderProtocol = "anthropic"
)

type DaemonConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type ProviderSettings struct {
	Enabled  bool             `json:"enabled"`
	Protocol ProviderProtocol `json:"protocol,omitempty"`
	APIKey   string           `json:"apiKey"`
	BaseURL  string           `json:"baseUrl,omitempty"`
}

func (p *ProviderSettings) UnmarshalJSON(data []byte) error {
	var raw struct {
		Enabled  bool             `json:"enabled"`
		Protocol ProviderProtocol `json:"protocol"`
		APIType  ProviderProtocol `json:"apiType"`
		APIKey   string           `json:"apiKey"`
		BaseURL  string           `json:"baseUrl"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	protocol := raw.Protocol
	if protocol == "" {
		protocol = raw.APIType
	}
	if protocol == "" {
		protocol = ProtocolOpenAI
	}
	*p = ProviderSettings{
		Enabled:  raw.Enabled,
		Protocol: protocol,
		APIKey:   raw.APIKey,
		BaseURL:  raw.BaseURL,
	}
	return nil
}

type ModelProviderRoute struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
}

type ModelRoute struct {
	Providers    []ModelProviderRoute `json:"providers"`
	Capabilities []string             `json:"capabilities"`
}

type ProjectToken struct {
	Token     string `json:"token"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

type Config struct {
	Daemon    DaemonConfig                `json:"daemon"`
	Providers map[string]ProviderSettings `json:"providers"`
	Models    map[string]ModelRoute       `json:"models"`
	Tokens    map[string]ProjectToken     `json:"tokens"`
}

type RouteTarget struct {
	Provider string
	Model    string
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content,omitempty"`
	Name    string `json:"name,omitempty"`
}

type ChatRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Stream      bool          `json:"stream,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	MaxTokens   *int          `json:"max_tokens,omitempty"`
	TopP        *float64      `json:"top_p,omitempty"`
}

type ChatChoice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason *string     `json:"finish_reason"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`
	TotalTokens      int `json:"total_tokens,omitempty"`
}

type ChatResponse struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created"`
	Model   string       `json:"model"`
	Choices []ChatChoice `json:"choices"`
	Usage   *Usage       `json:"usage,omitempty"`
}

type StreamChoice struct {
	Index        int                    `json:"index"`
	Delta        map[string]interface{} `json:"delta"`
	FinishReason *string                `json:"finish_reason"`
}

type StreamChunk struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []StreamChoice `json:"choices"`
}

type EmbeddingRequest struct {
	Model string      `json:"model"`
	Input interface{} `json:"input"`
}

type EmbeddingData struct {
	Object    string    `json:"object"`
	Index     int       `json:"index"`
	Embedding []float64 `json:"embedding"`
}

type EmbeddingResponse struct {
	Object string          `json:"object"`
	Data   []EmbeddingData `json:"data"`
	Model  string          `json:"model"`
	Usage  *Usage          `json:"usage,omitempty"`
}

type AnthropicContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type AnthropicMessage struct {
	Role    string      `json:"role"`
	Content interface{} `json:"content"`
}

type AnthropicMessageRequest struct {
	Model       string             `json:"model"`
	Messages    []AnthropicMessage `json:"messages"`
	System      string             `json:"system,omitempty"`
	MaxTokens   *int               `json:"max_tokens,omitempty"`
	Temperature *float64           `json:"temperature,omitempty"`
	TopP        *float64           `json:"top_p,omitempty"`
	Stream      bool               `json:"stream,omitempty"`
}

type AnthropicUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type AnthropicMessageResponse struct {
	ID           string                  `json:"id"`
	Type         string                  `json:"type"`
	Role         string                  `json:"role"`
	Model        string                  `json:"model"`
	Content      []AnthropicContentBlock `json:"content"`
	StopReason   *string                 `json:"stop_reason"`
	StopSequence *string                 `json:"stop_sequence,omitempty"`
	Usage        *AnthropicUsage         `json:"usage,omitempty"`
}

type AnthropicCompletionRequest struct {
	Model             string   `json:"model"`
	Prompt            string   `json:"prompt"`
	MaxTokensToSample *int     `json:"max_tokens_to_sample,omitempty"`
	Temperature       *float64 `json:"temperature,omitempty"`
	TopP              *float64 `json:"top_p,omitempty"`
	Stream            bool     `json:"stream,omitempty"`
	StopSequences     []string `json:"stop_sequences,omitempty"`
}

type AnthropicCompletionResponse struct {
	Type       string  `json:"type"`
	ID         string  `json:"id"`
	Model      string  `json:"model"`
	Completion string  `json:"completion"`
	StopReason *string `json:"stop_reason"`
}

type AnthropicCountTokensRequest struct {
	Model    string             `json:"model"`
	Messages []AnthropicMessage `json:"messages,omitempty"`
	System   string             `json:"system,omitempty"`
}

type AnthropicCountTokensResponse struct {
	InputTokens int `json:"input_tokens"`
}

type AnthropicEvent map[string]interface{}
