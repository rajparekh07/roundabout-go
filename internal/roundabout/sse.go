package roundabout

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

type sseMessage struct {
	Event string
	Data  string
}

func parseSSE(reader io.Reader, emit func(sseMessage) bool) error {
	br := bufio.NewReader(reader)
	var event string
	var data []string

	flush := func() bool {
		if event == "" && len(data) == 0 {
			return true
		}
		message := sseMessage{
			Event: event,
			Data:  strings.Join(data, "\n"),
		}
		event = ""
		data = nil
		return emit(message)
	}

	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if !flush() {
					return nil
				}
			case strings.HasPrefix(line, "event:"):
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if err == io.EOF {
			flush()
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeOpenAIEvent(w http.ResponseWriter, flusher http.Flusher, chunk interface{}) error {
	raw, err := json.Marshal(chunk)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte("data: ")); err != nil {
		return err
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if _, err := w.Write([]byte("\n\n")); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func writeOpenAIDone(w http.ResponseWriter, flusher http.Flusher) error {
	if _, err := w.Write([]byte("data: [DONE]\n\n")); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func writeAnthropicEvent(w http.ResponseWriter, flusher http.Flusher, event AnthropicEvent) error {
	eventType, _ := event["type"].(string)
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte("event: " + eventType + "\n")); err != nil {
		return err
	}
	if _, err := w.Write([]byte("data: ")); err != nil {
		return err
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if _, err := w.Write([]byte("\n\n")); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
