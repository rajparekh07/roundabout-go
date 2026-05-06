package roundabout

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

type ProxyError struct {
	Message    string
	StatusCode int
	Code       string
	Retriable  bool
	Type       string
}

func (e *ProxyError) Error() string {
	return e.Message
}

func NewProxyError(message string, statusCode int, code string) *ProxyError {
	return &ProxyError{Message: message, StatusCode: statusCode, Code: code, Type: "proxy_error"}
}

func providerError(message string, statusCode int, code string, retriable bool) *ProxyError {
	return &ProxyError{Message: message, StatusCode: statusCode, Code: code, Retriable: retriable, Type: "provider_error"}
}

func openAIErrorBody(err error) (int, map[string]interface{}) {
	var proxy *ProxyError
	if errors.As(err, &proxy) {
		return proxy.StatusCode, map[string]interface{}{
			"error": map[string]interface{}{
				"message": proxy.Message,
				"type":    proxy.Type,
				"code":    proxy.Code,
			},
		}
	}
	return http.StatusInternalServerError, map[string]interface{}{
		"error": map[string]interface{}{
			"message": "Unexpected proxy error",
			"type":    "internal_server_error",
			"code":    "internal_error",
		},
	}
}

func anthropicErrorBody(err error) (int, map[string]interface{}) {
	var proxy *ProxyError
	if errors.As(err, &proxy) {
		return proxy.StatusCode, map[string]interface{}{
			"type": "error",
			"error": map[string]interface{}{
				"type":    proxy.Type,
				"message": proxy.Message,
			},
		}
	}
	return http.StatusInternalServerError, map[string]interface{}{
		"type": "error",
		"error": map[string]interface{}{
			"type":    "internal_server_error",
			"message": "Unexpected proxy error",
		},
	}
}

func ensureOK(response *http.Response) error {
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(response.Body)
	message := fmt.Sprintf("Provider error %d", response.StatusCode)
	var parsed map[string]interface{}
	if json.Unmarshal(payload, &parsed) == nil {
		if errObj, ok := parsed["error"].(map[string]interface{}); ok {
			if value, ok := errObj["message"].(string); ok && value != "" {
				message = value
			}
		} else if value, ok := parsed["message"].(string); ok && value != "" {
			message = value
		}
	} else if len(payload) > 0 {
		message = string(payload)
	}
	return providerError(message, mapStatusCode(response.StatusCode), mapErrorCode(response.StatusCode), response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests)
}

func mapStatusCode(status int) int {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return http.StatusBadGateway
	}
	return status
}

func mapErrorCode(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return "provider_rate_limited"
	case status >= 500:
		return "provider_unavailable"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "provider_auth_failed"
	default:
		return "provider_bad_request"
	}
}

func isRetriable(err error) bool {
	var proxy *ProxyError
	return errors.As(err, &proxy) && proxy.Retriable
}
