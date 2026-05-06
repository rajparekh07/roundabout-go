package roundabout

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type DebugLogger struct {
	Enabled bool
}

func (l DebugLogger) Log(event string, payload interface{}) {
	if !l.Enabled {
		return
	}
	raw, err := json.Marshal(map[string]interface{}{
		"event": event,
		"time":  time.Now().UTC().Format(time.RFC3339Nano),
		"data":  payload,
	})
	if err != nil {
		return
	}
	fmt.Fprintln(os.Stderr, string(raw))
}
