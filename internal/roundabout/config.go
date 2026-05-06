package roundabout

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func DefaultConfig() Config {
	return Config{
		Daemon:    DaemonConfig{Host: "127.0.0.1", Port: 4317},
		Providers: map[string]ProviderSettings{},
		Models:    map[string]ModelRoute{},
		Tokens:    map[string]ProjectToken{},
	}
}

func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".roundabout", "config.json"), nil
}

func LoadConfig(path string) (Config, error) {
	if path == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return Config{}, err
		}
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return Config{}, err
	}

	config := DefaultConfig()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, err
	}
	if err := validateConfig(config); err != nil {
		return Config{}, err
	}
	if config.Daemon.Host == "" {
		config.Daemon.Host = "127.0.0.1"
	}
	if config.Daemon.Port == 0 {
		config.Daemon.Port = 4317
	}
	if config.Providers == nil {
		config.Providers = map[string]ProviderSettings{}
	}
	if config.Models == nil {
		config.Models = map[string]ModelRoute{}
	}
	if config.Tokens == nil {
		config.Tokens = map[string]ProjectToken{}
	}
	return config, nil
}

func SaveConfig(config Config, path string) error {
	if path == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return err
		}
	}
	if err := validateConfig(config); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(path, raw, 0o600)
}

func validateConfig(config Config) error {
	if config.Daemon.Port < 0 || config.Daemon.Port > 65535 {
		return fmt.Errorf("daemon.port must be between 1 and 65535")
	}
	for name, settings := range config.Providers {
		if name == "" {
			return fmt.Errorf("provider name cannot be empty")
		}
		if settings.Protocol != ProtocolOpenAI && settings.Protocol != ProtocolAnthropic {
			return fmt.Errorf("provider %q protocol must be openai or anthropic", name)
		}
		if settings.APIKey == "" {
			return fmt.Errorf("provider %q apiKey cannot be empty", name)
		}
	}
	for name, route := range config.Models {
		if name == "" {
			return fmt.Errorf("model name cannot be empty")
		}
		if len(route.Providers) == 0 {
			return fmt.Errorf("model %q needs at least one provider route", name)
		}
		if len(route.Capabilities) == 0 {
			return fmt.Errorf("model %q needs at least one capability", name)
		}
		for _, cap := range route.Capabilities {
			if cap != "chat" && cap != "embeddings" {
				return fmt.Errorf("model %q has unsupported capability %q", name, cap)
			}
		}
		for _, provider := range route.Providers {
			if provider.Provider == "" {
				return fmt.Errorf("model %q has an empty provider route", name)
			}
		}
	}
	return nil
}

func ConfigPathOrDefault(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	return DefaultConfigPath()
}
