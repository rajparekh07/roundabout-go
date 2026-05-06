package roundabout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigDefaultsWhenAbsent(t *testing.T) {
	config, err := LoadConfig(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if config.Daemon.Port != 4317 {
		t.Fatalf("expected default port, got %d", config.Daemon.Port)
	}
	if len(config.Models) != 0 {
		t.Fatalf("expected no models, got %d", len(config.Models))
	}
}

func TestLoadConfigNormalizesLegacyAPIType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	err := os.WriteFile(path, []byte(`{
  "daemon": {"host": "127.0.0.1", "port": 4317},
  "providers": {
    "gateway": {"enabled": true, "apiType": "anthropic", "apiKey": "sk"}
  },
  "models": {},
  "tokens": {}
}`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Providers["gateway"].Protocol != ProtocolAnthropic {
		t.Fatalf("expected anthropic protocol, got %s", config.Providers["gateway"].Protocol)
	}
}

func TestLoadConfigRejectsLegacyAliases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	err := os.WriteFile(path, []byte(`{
  "daemon": {"host": "127.0.0.1", "port": 4317},
  "providers": {},
  "aliases": {},
  "models": {},
  "tokens": {}
}`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = LoadConfig(path)
	if err == nil || !strings.Contains(err.Error(), "aliases") {
		t.Fatalf("expected aliases rejection, got %v", err)
	}
}
