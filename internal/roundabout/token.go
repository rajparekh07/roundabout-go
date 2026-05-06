package roundabout

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

func GenerateToken() (string, error) {
	value, err := randomHex(24)
	if err != nil {
		return "", err
	}
	return "rb_" + value, nil
}

func randomHex(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func upsertToken(config *Config, project string, tokenValue string) {
	if config.Tokens == nil {
		config.Tokens = map[string]ProjectToken{}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	current := config.Tokens[project]
	createdAt := current.CreatedAt
	if createdAt == "" {
		createdAt = now
	}
	config.Tokens[project] = ProjectToken{
		Token:     tokenValue,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}
}

func tokenPreview(token string) string {
	if len(token) <= 10 {
		return token
	}
	return token[:7] + "..." + token[len(token)-4:]
}
