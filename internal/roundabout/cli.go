package roundabout

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const Version = "0.1.0"

func RunCLI(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printUsage(stdout)
		return 0
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Fprintf(stdout, "roundabout-go %s\n", Version)
		return 0
	}

	var err error
	switch args[0] {
	case "setup":
		err = runSetup(args[1:], stdin, stdout)
	case "start":
		err = runStart(ctx, args[1:], stdout)
	case "token":
		err = runToken(args[1:], stdout)
	case "status":
		err = runStatus(args[1:], stdout)
	default:
		err = fmt.Errorf("unknown command: %s", args[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func printUsage(out io.Writer) {
	fmt.Fprintln(out, "roundabout-go - local OpenAI/Anthropic-compatible LLM gateway")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Commands:")
	fmt.Fprintln(out, "  setup [--config path]")
	fmt.Fprintln(out, "  start [--config path] [--debug]")
	fmt.Fprintln(out, "  token create <project> [--config path]")
	fmt.Fprintln(out, "  token rotate <project> [--config path]")
	fmt.Fprintln(out, "  token show <project> [--config path]")
	fmt.Fprintln(out, "  token list [--config path]")
	fmt.Fprintln(out, "  status [--config path]")
}

func runSetup(args []string, stdin io.Reader, stdout io.Writer) error {
	configPath, args := extractStringFlag(args, "config")
	if len(args) > 0 {
		return fmt.Errorf("unexpected setup arguments: %s", strings.Join(args, " "))
	}
	config, err := LoadConfig(configPath)
	if err != nil {
		return err
	}
	reader := bufio.NewReader(stdin)

	host, err := promptLine(reader, stdout, "Daemon host", config.Daemon.Host)
	if err != nil {
		return err
	}
	portValue, err := promptLine(reader, stdout, "Daemon port", strconv.Itoa(config.Daemon.Port))
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portValue)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid daemon port")
	}
	config.Daemon = DaemonConfig{Host: host, Port: port}

	configureBuiltinProvider(reader, stdout, &config, "openai", "OpenAI", ProtocolOpenAI)
	configureBuiltinProvider(reader, stdout, &config, "anthropic", "Anthropic", ProtocolAnthropic)
	configureBuiltinProvider(reader, stdout, &config, "openrouter", "OpenRouter", ProtocolOpenAI)

	for promptBool(reader, stdout, "Add a custom provider?", false) {
		name, err := promptLine(reader, stdout, "Custom provider name", "")
		if err != nil {
			return err
		}
		protocolValue, err := promptLine(reader, stdout, "API protocol (openai/anthropic)", "openai")
		if err != nil {
			return err
		}
		protocol := ProviderProtocol(protocolValue)
		if protocol != ProtocolOpenAI && protocol != ProtocolAnthropic {
			return fmt.Errorf("invalid provider protocol: %s", protocolValue)
		}
		apiKey, err := promptLine(reader, stdout, name+" API key", "")
		if err != nil {
			return err
		}
		baseURL, err := promptLine(reader, stdout, name+" base URL", "")
		if err != nil {
			return err
		}
		config.Providers[name] = ProviderSettings{Enabled: true, Protocol: protocol, APIKey: apiKey, BaseURL: baseURL}
	}

	if promptBool(reader, stdout, "Create default models?", len(config.Models) == 0) {
		seedModels(reader, stdout, &config)
	}

	project, err := promptLine(reader, stdout, "Create an initial project token for", "default")
	if err != nil {
		return err
	}
	token, err := GenerateToken()
	if err != nil {
		return err
	}
	upsertToken(&config, project, token)

	if err := SaveConfig(config, configPath); err != nil {
		return err
	}
	path, _ := ConfigPathOrDefault(configPath)
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "Config updated")
	fmt.Fprintln(stdout, "Config:", path)
	return nil
}

func configureBuiltinProvider(reader *bufio.Reader, stdout io.Writer, config *Config, name string, label string, protocol ProviderProtocol) {
	current, ok := config.Providers[name]
	enabled := ok && current.Enabled
	if !promptBool(reader, stdout, "Enable "+label+"?", enabled) {
		return
	}
	defaultKey := ""
	if current.APIKey != "" {
		defaultKey = current.APIKey
	}
	apiKey, _ := promptLine(reader, stdout, label+" API key", defaultKey)
	config.Providers[name] = ProviderSettings{
		Enabled:  true,
		Protocol: protocol,
		APIKey:   apiKey,
		BaseURL:  current.BaseURL,
	}
}

func seedModels(reader *bufio.Reader, stdout io.Writer, config *Config) {
	if config.Models == nil {
		config.Models = map[string]ModelRoute{}
	}
	chatProvider := firstEnabledProvider(*config, "chat")
	embeddingProvider := firstEnabledProvider(*config, "embeddings")
	if chatProvider != "" {
		smartProvider, _ := promptLine(reader, stdout, "Provider for smart model", chatProvider)
		smartModel, _ := promptLine(reader, stdout, "Model name for smart", defaultModelForProvider(*config, smartProvider))
		config.Models["smart"] = ModelRoute{
			Providers:    []ModelProviderRoute{{Provider: smartProvider, Model: smartModel}},
			Capabilities: []string{"chat"},
		}
		fastProvider, _ := promptLine(reader, stdout, "Provider for fast model", smartProvider)
		fastModel, _ := promptLine(reader, stdout, "Model name for fast", defaultModelForProvider(*config, fastProvider))
		config.Models["fast"] = ModelRoute{
			Providers:    []ModelProviderRoute{{Provider: fastProvider, Model: fastModel}},
			Capabilities: []string{"chat"},
		}
	}
	if embeddingProvider != "" {
		embedProvider, _ := promptLine(reader, stdout, "Provider for embed model", embeddingProvider)
		embedModel, _ := promptLine(reader, stdout, "Model name for embed", "text-embedding-3-small")
		config.Models["embed"] = ModelRoute{
			Providers:    []ModelProviderRoute{{Provider: embedProvider, Model: embedModel}},
			Capabilities: []string{"embeddings"},
		}
	}
}

func runStart(ctx context.Context, args []string, stdout io.Writer) error {
	configPath, args := extractStringFlag(args, "config")
	debug, args := extractBoolFlag(args, "debug")
	if len(args) > 0 {
		return fmt.Errorf("unexpected start arguments: %s", strings.Join(args, " "))
	}
	config, err := LoadConfig(configPath)
	if err != nil {
		return err
	}
	server := NewServer(config, nil, DebugLogger{Enabled: debug})

	fmt.Fprintf(stdout, "\nroundabout-go v%s\n\n", Version)
	fmt.Fprintf(stdout, "Daemon: http://%s:%d\n", config.Daemon.Host, config.Daemon.Port)
	if debug {
		fmt.Fprintln(stdout, "Debug: enabled")
	}
	printProviders(stdout, config)
	printModels(stdout, config)
	fmt.Fprintln(stdout, "Ready")

	runCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.ListenAndServe(runCtx)
}

func runToken(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("token command requires create, rotate, show, or list")
	}
	command := args[0]
	configPath, remaining := extractStringFlag(args[1:], "config")
	config, err := LoadConfig(configPath)
	if err != nil {
		return err
	}
	switch command {
	case "create":
		project, err := oneProjectArg(remaining)
		if err != nil {
			return err
		}
		token, err := GenerateToken()
		if err != nil {
			return err
		}
		upsertToken(&config, project, token)
		if err := SaveConfig(config, configPath); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "\nCreated token for %s\n\n%s\n\n", project, token)
	case "rotate":
		project, err := oneProjectArg(remaining)
		if err != nil {
			return err
		}
		token, err := GenerateToken()
		if err != nil {
			return err
		}
		upsertToken(&config, project, token)
		if err := SaveConfig(config, configPath); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "\nRotated token for %s\n\n%s\n\nPrevious token is no longer valid.\n", project, token)
	case "show":
		project, err := oneProjectArg(remaining)
		if err != nil {
			return err
		}
		token, ok := config.Tokens[project]
		if !ok {
			fmt.Fprintf(stdout, "\nNo token found for %s\n\n", project)
			return nil
		}
		fmt.Fprintf(stdout, "\nToken for %s\n\n%s\n\n", project, token.Token)
	case "list":
		if len(remaining) > 0 {
			return fmt.Errorf("unexpected token list arguments: %s", strings.Join(remaining, " "))
		}
		projects := make([]string, 0, len(config.Tokens))
		for project := range config.Tokens {
			projects = append(projects, project)
		}
		sort.Strings(projects)
		fmt.Fprintln(stdout, "\nProject\tToken\tUpdated")
		for _, project := range projects {
			token := config.Tokens[project]
			fmt.Fprintf(stdout, "%s\t%s\t%s\n", project, tokenPreview(token.Token), dateOnly(token.UpdatedAt))
		}
		fmt.Fprintln(stdout)
	default:
		return fmt.Errorf("unknown token command: %s", command)
	}
	return nil
}

func runStatus(args []string, stdout io.Writer) error {
	configPath, args := extractStringFlag(args, "config")
	if len(args) > 0 {
		return fmt.Errorf("unexpected status arguments: %s", strings.Join(args, " "))
	}
	config, err := LoadConfig(configPath)
	if err != nil {
		return err
	}
	path, _ := ConfigPathOrDefault(configPath)
	fmt.Fprintln(stdout, "Config:", path)
	fmt.Fprintln(stdout, "Daemon:", DaemonURL(config))
	fmt.Fprintln(stdout, "Health:", checkHealth(config))
	printProviders(stdout, config)
	fmt.Fprintln(stdout, "Models:", len(config.Models))
	fmt.Fprintln(stdout, "Tokens:", len(config.Tokens))
	return nil
}

func checkHealth(config Config) string {
	client := http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(HealthURL(config))
	if err != nil {
		return "not running"
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "unreachable"
	}
	var body map[string]interface{}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return "unreachable"
	}
	if ok, _ := body["ok"].(bool); ok {
		return "running"
	}
	return "unreachable"
}

func promptLine(reader *bufio.Reader, out io.Writer, message string, defaultValue string) (string, error) {
	if defaultValue != "" {
		fmt.Fprintf(out, "%s [%s]: ", message, defaultValue)
	} else {
		fmt.Fprintf(out, "%s: ", message)
	}
	value, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultValue, nil
	}
	return value, nil
}

func promptBool(reader *bufio.Reader, out io.Writer, message string, defaultValue bool) bool {
	defaultLabel := "y/N"
	if defaultValue {
		defaultLabel = "Y/n"
	}
	value, err := promptLine(reader, out, message+" ("+defaultLabel+")", "")
	if err != nil || value == "" {
		return defaultValue
	}
	value = strings.ToLower(value)
	return value == "y" || value == "yes" || value == "true"
}

func extractStringFlag(args []string, name string) (string, []string) {
	flag := "--" + name
	result := make([]string, 0, len(args))
	var value string
	for i := 0; i < len(args); i++ {
		current := args[i]
		if current == flag && i+1 < len(args) {
			value = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(current, flag+"=") {
			value = strings.TrimPrefix(current, flag+"=")
			continue
		}
		result = append(result, current)
	}
	return value, result
}

func extractBoolFlag(args []string, name string) (bool, []string) {
	flag := "--" + name
	result := make([]string, 0, len(args))
	var value bool
	for _, current := range args {
		if current == flag {
			value = true
			continue
		}
		result = append(result, current)
	}
	return value, result
}

func oneProjectArg(args []string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("expected exactly one project argument")
	}
	return args[0], nil
}

func firstEnabledProvider(config Config, capability string) string {
	names := make([]string, 0, len(config.Providers))
	for name, settings := range config.Providers {
		if !settings.Enabled {
			continue
		}
		if capability == "embeddings" && !supportsEmbeddings(name, settings.Protocol) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func defaultModelForProvider(config Config, provider string) string {
	settings := config.Providers[provider]
	if settings.Protocol == ProtocolAnthropic {
		return "claude-sonnet-4-0"
	}
	if provider == "openrouter" {
		return "openai/gpt-5.4"
	}
	return "gpt-5.4"
}

func printProviders(out io.Writer, config Config) {
	names := make([]string, 0, len(config.Providers))
	for name, settings := range config.Providers {
		if settings.Enabled {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return
	}
	fmt.Fprintln(out, "\nProviders:")
	for _, name := range names {
		fmt.Fprintf(out, "  %s\t%s\n", name, config.Providers[name].Protocol)
	}
}

func printModels(out io.Writer, config Config) {
	names := make([]string, 0, len(config.Models))
	for name := range config.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return
	}
	fmt.Fprintln(out, "\nModels:")
	for _, name := range names {
		route := config.Models[name]
		provider := "-"
		model := "-"
		if len(route.Providers) > 0 {
			provider = route.Providers[0].Provider
			model = route.Providers[0].Model
			if model == "" {
				model = name
			}
		}
		fmt.Fprintf(out, "  %s\t%s\t%s\n", name, provider, model)
	}
	fmt.Fprintln(out)
}

func dateOnly(value string) string {
	if len(value) >= 10 {
		return value[:10]
	}
	return value
}
