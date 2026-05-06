# Roundabout Go

Roundabout Go is a dependency-light Go port of [Roundabout](https://github.com/rajparekh07/roundabout), a local LLM gateway you run on your own machine.

It starts a daemon on `localhost`, exposes OpenAI-compatible and Anthropic-compatible endpoints, and routes stable local model names to upstream providers like OpenAI, Anthropic, OpenRouter, or custom compatible gateways.

## What It Does

- runs a local daemon with one project-token auth model
- exposes OpenAI-style chat, embeddings, and models endpoints
- exposes Anthropic-style messages, completions, and token counting endpoints
- resolves local model aliases to provider/model targets
- supports ordered provider fallback for retriable upstream failures
- supports OpenAI-compatible and Anthropic-compatible custom providers
- streams OpenAI and Anthropic SSE responses

## Install

```bash
go install github.com/rajparekh07/roundabout-go/cmd/roundabout-go@latest
```

## Quick Start

1. Run the setup wizard:

```bash
roundabout-go setup
```

2. Start the daemon:

```bash
roundabout-go start
```

3. Generate a token for a local client:

```bash
roundabout-go token create my-app
```

4. Point your client at the local daemon:

OpenAI-style:

```bash
curl http://127.0.0.1:4317/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer rb_your_token" \
  -d '{
    "model": "smart",
    "messages": [
      {"role": "user", "content": "Say hello"}
    ]
  }'
```

Anthropic-style:

```bash
curl http://127.0.0.1:4317/v1/messages \
  -H "Content-Type: application/json" \
  -H "x-api-key: rb_your_token" \
  -d '{
    "model": "smart",
    "max_tokens": 128,
    "messages": [
      {"role": "user", "content": "Say hello"}
    ]
  }'
```

## Commands

```bash
roundabout-go setup
roundabout-go start
roundabout-go start --debug
roundabout-go token create my-app
roundabout-go token rotate my-app
roundabout-go token show my-app
roundabout-go token list
roundabout-go status
```

Each command that reads config accepts `--config <path>`.

## Config

By default Roundabout Go stores config in `~/.roundabout/config.json`.

```json
{
  "daemon": {
    "host": "127.0.0.1",
    "port": 4317
  },
  "providers": {
    "openai": {
      "enabled": true,
      "protocol": "openai",
      "apiKey": "sk-openai"
    },
    "my-gateway": {
      "enabled": true,
      "protocol": "anthropic",
      "apiKey": "sk-gateway",
      "baseUrl": "https://gateway.example.com/v1"
    }
  },
  "models": {
    "smart": {
      "providers": [
        { "provider": "my-gateway", "model": "claude-sonnet-custom" },
        { "provider": "openai", "model": "gpt-5.4" }
      ],
      "capabilities": ["chat"]
    }
  },
  "tokens": {
    "my-app": {
      "token": "rb_example",
      "createdAt": "2026-01-01T00:00:00Z",
      "updatedAt": "2026-01-01T00:00:00Z"
    }
  }
}
```

Key config sections:

- `daemon`: local bind host and port
- `providers`: named upstream providers with `protocol` of `openai` or `anthropic`
- `models`: local model names and ordered provider routes
- `tokens`: local client tokens accepted by the daemon

Legacy provider configs using `apiType` are normalized to `protocol` on load.

## API Surfaces

OpenAI-compatible:

- `POST /v1/chat/completions`
- `POST /v1/embeddings`
- `GET /v1/models`

Anthropic-compatible:

- `POST /v1/messages`
- `POST /v1/complete`
- `POST /v1/messages/count_tokens`

Auth:

- OpenAI-style endpoints accept `Authorization: Bearer <project-token>`
- Anthropic-style endpoints accept either `x-api-key: <project-token>` or Bearer auth

## Development

```bash
go test ./...
go run ./cmd/roundabout-go --help
```

## License

MIT. See [LICENSE](LICENSE).
