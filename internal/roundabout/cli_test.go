package roundabout

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCLICreatesAndShowsToken(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	var out bytes.Buffer
	var errOut bytes.Buffer

	code := RunCLI(context.Background(), []string{"token", "create", "app", "--config", configPath}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("create failed: %s", errOut.String())
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"app"`) {
		t.Fatalf("expected config to contain app token: %s", raw)
	}
	token := regexp.MustCompile(`rb_[0-9a-f]{48}`).FindString(out.String())
	if token == "" {
		t.Fatalf("expected token in output: %s", out.String())
	}

	out.Reset()
	code = RunCLI(context.Background(), []string{"token", "show", "app", "--config", configPath}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("show failed: %s", errOut.String())
	}
	if !strings.Contains(out.String(), token) {
		t.Fatalf("show output did not include full token: %s", out.String())
	}
}

func TestCLIStatusReportsHealth(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	config := DefaultConfig()
	if err := SaveConfig(config, configPath); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	var errOut bytes.Buffer
	code := RunCLI(context.Background(), []string{"status", "--config", configPath}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("status failed: %s", errOut.String())
	}
	if !strings.Contains(out.String(), "Daemon:") || !strings.Contains(out.String(), "Health:") {
		t.Fatalf("unexpected status output: %s", out.String())
	}
}
