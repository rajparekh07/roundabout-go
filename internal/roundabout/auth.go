package roundabout

import "strings"

func ValidateAPIToken(headers map[string]string, config Config) (string, bool) {
	if authorization := headers["authorization"]; strings.HasPrefix(authorization, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		if project, ok := projectByToken(token, config); ok {
			return project, true
		}
	}
	if apiKey := headers["x-api-key"]; apiKey != "" {
		if project, ok := projectByToken(apiKey, config); ok {
			return project, true
		}
	}
	return "", false
}

func projectByToken(token string, config Config) (string, bool) {
	for project, current := range config.Tokens {
		if current.Token == token {
			return project, true
		}
	}
	return "", false
}
