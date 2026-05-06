package roundabout

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type Server struct {
	config  Config
	service *Service
	logger  DebugLogger
	mux     *http.ServeMux
}

func NewServer(config Config, client HTTPClient, logger DebugLogger) *Server {
	server := &Server{
		config:  config,
		service: NewService(config, client),
		logger:  logger,
		mux:     http.NewServeMux(),
	}
	server.routes()
	return server
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.logger.Log("request.received", map[string]interface{}{
			"method":  r.Method,
			"url":     r.URL.String(),
			"headers": r.Header,
		})
		if r.URL.Path != "/healthz" {
			headers := map[string]string{
				"authorization": r.Header.Get("authorization"),
				"x-api-key":     r.Header.Get("x-api-key"),
			}
			if _, ok := ValidateAPIToken(headers, s.config); !ok {
				if isAnthropicPath(r.URL.Path) {
					s.logger.Log("auth.failed", map[string]interface{}{"surface": "anthropic", "url": r.URL.String()})
					writeJSON(w, http.StatusUnauthorized, map[string]interface{}{
						"type": "error",
						"error": map[string]interface{}{
							"type":    "authentication_error",
							"message": "Invalid or missing api key",
						},
					})
					return
				}
				s.logger.Log("auth.failed", map[string]interface{}{"surface": "openai", "url": r.URL.String()})
				writeJSON(w, http.StatusUnauthorized, map[string]interface{}{
					"error": map[string]interface{}{
						"message": "Invalid or missing bearer token",
						"type":    "authentication_error",
						"code":    "invalid_api_key",
					},
				})
				return
			}
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) ListenAndServe(ctx context.Context) error {
	httpServer := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", s.config.Daemon.Host, s.config.Daemon.Port),
		Handler: s.Handler(),
	}
	errs := make(chan error, 1)
	go func() {
		errs <- httpServer.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return nil
	case err := <-errs:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.health)
	s.mux.HandleFunc("GET /v1/models", s.models)
	s.mux.HandleFunc("POST /v1/chat/completions", s.chatCompletions)
	s.mux.HandleFunc("POST /v1/embeddings", s.embeddings)
	s.mux.HandleFunc("POST /v1/messages", s.messages)
	s.mux.HandleFunc("POST /v1/complete", s.complete)
	s.mux.HandleFunc("POST /v1/messages/count_tokens", s.countTokens)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":     true,
		"host":   s.config.Daemon.Host,
		"port":   s.config.Daemon.Port,
		"models": len(s.config.Models),
	})
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	data := make([]map[string]interface{}, 0, len(s.config.Models))
	for id, route := range s.config.Models {
		ownedBy := ""
		if len(route.Providers) > 0 {
			ownedBy = route.Providers[0].Provider
		}
		data = append(data, map[string]interface{}{
			"id":       id,
			"object":   "model",
			"created":  0,
			"owned_by": ownedBy,
		})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"object": "list",
		"data":   data,
	})
}

func (s *Server) chatCompletions(w http.ResponseWriter, r *http.Request) {
	var request ChatRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	s.logger.Log("request.body", map[string]interface{}{"url": r.URL.String(), "body": request})
	if request.Stream {
		chunks, errs, err := s.service.StreamChat(r.Context(), request)
		if err != nil {
			status, body := openAIErrorBody(err)
			s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
			writeJSON(w, status, body)
			return
		}
		s.writeOpenAIStream(w, r, chunks, errs)
		return
	}
	response, err := s.service.Chat(r.Context(), request)
	if err != nil {
		status, body := openAIErrorBody(err)
		s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
		writeJSON(w, status, body)
		return
	}
	s.logger.Log("response.body", map[string]interface{}{"url": r.URL.String(), "body": response})
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) embeddings(w http.ResponseWriter, r *http.Request) {
	var request EmbeddingRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	s.logger.Log("request.body", map[string]interface{}{"url": r.URL.String(), "body": request})
	response, err := s.service.Embeddings(r.Context(), request)
	if err != nil {
		status, body := openAIErrorBody(err)
		s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
		writeJSON(w, status, body)
		return
	}
	s.logger.Log("response.body", map[string]interface{}{"url": r.URL.String(), "body": response})
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) messages(w http.ResponseWriter, r *http.Request) {
	var request AnthropicMessageRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	s.logger.Log("request.body", map[string]interface{}{"url": r.URL.String(), "body": request})
	if request.Stream {
		events, errs, err := s.service.StreamMessages(r.Context(), request)
		if err != nil {
			status, body := anthropicErrorBody(err)
			s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
			writeJSON(w, status, body)
			return
		}
		s.writeAnthropicStream(w, r, events, errs)
		return
	}
	response, err := s.service.Messages(r.Context(), request)
	if err != nil {
		status, body := anthropicErrorBody(err)
		s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
		writeJSON(w, status, body)
		return
	}
	s.logger.Log("response.body", map[string]interface{}{"url": r.URL.String(), "body": response})
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) complete(w http.ResponseWriter, r *http.Request) {
	var request AnthropicCompletionRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	s.logger.Log("request.body", map[string]interface{}{"url": r.URL.String(), "body": request})
	if request.Stream {
		events, errs, err := s.service.StreamComplete(r.Context(), request)
		if err != nil {
			status, body := anthropicErrorBody(err)
			s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
			writeJSON(w, status, body)
			return
		}
		s.writeAnthropicStream(w, r, events, errs)
		return
	}
	response, err := s.service.Complete(r.Context(), request)
	if err != nil {
		status, body := anthropicErrorBody(err)
		s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
		writeJSON(w, status, body)
		return
	}
	s.logger.Log("response.body", map[string]interface{}{"url": r.URL.String(), "body": response})
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) countTokens(w http.ResponseWriter, r *http.Request) {
	var request AnthropicCountTokensRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	s.logger.Log("request.body", map[string]interface{}{"url": r.URL.String(), "body": request})
	response, err := s.service.CountTokens(r.Context(), request)
	if err != nil {
		status, body := anthropicErrorBody(err)
		s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "body": body})
		writeJSON(w, status, body)
		return
	}
	s.logger.Log("response.body", map[string]interface{}{"url": r.URL.String(), "body": response})
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) writeOpenAIStream(w http.ResponseWriter, r *http.Request, chunks <-chan StreamChunk, errs <-chan error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("content-type", "text/event-stream; charset=utf-8")
	w.Header().Set("cache-control", "no-cache")
	w.Header().Set("connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	for chunk := range chunks {
		s.logger.Log("response.stream.chunk", map[string]interface{}{"url": r.URL.String(), "chunk": chunk})
		if err := writeOpenAIEvent(w, flusher, chunk); err != nil {
			return
		}
	}
	if err := <-errs; err != nil {
		status, body := openAIErrorBody(err)
		s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "status": status, "body": body})
	}
	_ = writeOpenAIDone(w, flusher)
}

func (s *Server) writeAnthropicStream(w http.ResponseWriter, r *http.Request, events <-chan AnthropicEvent, errs <-chan error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("content-type", "text/event-stream; charset=utf-8")
	w.Header().Set("cache-control", "no-cache")
	w.Header().Set("connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	for event := range events {
		s.logger.Log("response.stream.chunk", map[string]interface{}{"url": r.URL.String(), "chunk": event})
		if err := writeAnthropicEvent(w, flusher, event); err != nil {
			return
		}
	}
	if err := <-errs; err != nil {
		status, body := anthropicErrorBody(err)
		s.logger.Log("response.error", map[string]interface{}{"url": r.URL.String(), "status": status, "body": body})
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target interface{}) bool {
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"error": err.Error()})
		return false
	}
	return true
}

func isAnthropicPath(path string) bool {
	path = strings.SplitN(path, "?", 2)[0]
	return path == "/v1/messages" || path == "/v1/complete" || path == "/v1/messages/count_tokens"
}
