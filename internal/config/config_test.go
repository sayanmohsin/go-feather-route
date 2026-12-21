package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadEnvironmentOverrides(t *testing.T) {
	config, err := Load("", map[string]string{
		"GOFEATHERROUTE_ADDR":            ":4100",
		"GOFEATHERROUTE_REQUEST_TIMEOUT": "2s",
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.Server.Address != ":4100" {
		t.Fatalf("address = %q", config.Server.Address)
	}
	if config.Server.RequestTimeout.String() != "2s" {
		t.Fatalf("timeout = %s", config.Server.RequestTimeout)
	}
}

func TestLoadYAMLCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		fail bool
	}{
		{name: "unknown fields remain accepted", data: "server:\n  address: ':4200'\n  future_field: value\n"},
		{name: "malformed document", data: "server: [\n", fail: true},
		{name: "duplicate keys", data: "server:\n  address: ':4200'\n  address: ':4300'\n", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path, map[string]string{})
			if (err != nil) != tc.fail {
				t.Fatalf("Load error = %v, want failure %v", err, tc.fail)
			}
			if !tc.fail && cfg.Server.Address != ":4200" {
				t.Fatalf("address = %q", cfg.Server.Address)
			}
		})
	}
}

func TestDiagnosticsAddressEnvironmentOverride(t *testing.T) {
	config, err := Load("", map[string]string{"GOFEATHERROUTE_PPROF_ADDR": "127.0.0.1:6060"})
	if err != nil {
		t.Fatal(err)
	}
	if config.Server.DiagnosticsAddress != "127.0.0.1:6060" {
		t.Fatalf("diagnostics address = %q", config.Server.DiagnosticsAddress)
	}
}

func TestLoadIncludesOllamaAliases(t *testing.T) {
	config, err := Load("../../config/defaults.yaml", map[string]string{"OLLAMA_API_KEY": "ollama"})
	if err != nil {
		t.Fatal(err)
	}
	ollama := config.Providers["ollama"]
	if ollama.BaseURL != "http://127.0.0.1:11434/v1" || ollama.ModelAliases["ollama-qwen3"] != "qwen3:4b" {
		t.Fatalf("ollama config = %+v", ollama)
	}
}

func TestOllamaEnvironmentOverrides(t *testing.T) {
	config, err := Load("../../config/defaults.yaml", map[string]string{
		"OLLAMA_API_BASE":        "http://host.docker.internal:11434/v1",
		"OLLAMA_CHAT_MODEL":      "qwen3:8b",
		"OLLAMA_EMBEDDING_MODEL": "nomic-embed-text:latest",
	})
	if err != nil {
		t.Fatal(err)
	}
	ollama := config.Providers["ollama"]
	if ollama.BaseURL != "http://host.docker.internal:11434/v1" || ollama.ModelAliases["ollama-qwen3"] != "qwen3:8b" || ollama.ModelAliases["ollama-nomic-embed"] != "nomic-embed-text:latest" {
		t.Fatalf("ollama overrides = %+v", ollama)
	}
}

func TestLoadRejectsUnknownProviderKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte("providers:\n  fake:\n    base_url: https://example.com/v1\n    api_key_env: FAKE_API_KEY\n    kind: unsupported\nroutes:\n  test-model: fake\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, map[string]string{"FAKE_API_KEY": "test"}); err == nil || !strings.Contains(err.Error(), ".kind must be") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadModelListBuildsLiteLLMStyleRoutes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte(`providers:
  deepseek:
    base_url: https://api.deepseek.com/v1
    api_key_env: DEEPSEEK_API_KEY
model_list:
  - model_name: deepseek-v4-flash
    provider: deepseek
    upstream_model: deepseek-chat
route_rules:
  - match: "deepseek/*"
    provider: deepseek
`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := Load(path, map[string]string{"DEEPSEEK_API_KEY": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if config.Routes["deepseek-v4-flash"] != "deepseek" {
		t.Fatalf("routes=%v", config.Routes)
	}
	if got := config.Providers["deepseek"].ModelAliases["deepseek-v4-flash"]; got != "deepseek-chat" {
		t.Fatalf("model alias=%q", got)
	}
	if len(config.RouteRules) != 1 || config.RouteRules[0].Match != "deepseek/*" {
		t.Fatalf("route rules=%v", config.RouteRules)
	}
}

func TestLoadModelRouteKeepsFallbackAndPricingConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte(`providers:
  primary:
    base_url: https://primary.example/v1
    api_key_env: PRIMARY_KEY
  backup:
    base_url: https://backup.example/v1
    api_key_env: BACKUP_KEY
model_list:
  - model_name: arbitrary-chat
    provider: primary
    upstream_model: vendor-chat
    fallbacks: [backup]
    input_cost_per_million_tokens: 0.25
    output_cost_per_million_tokens: 1.25
`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, map[string]string{"PRIMARY_KEY": "primary", "BACKUP_KEY": "backup"})
	if err != nil {
		t.Fatal(err)
	}
	route := loaded.ModelList[0]
	if len(route.Fallbacks) != 1 || route.Fallbacks[0] != "backup" || route.InputCost != 0.25 || route.OutputCost != 1.25 {
		t.Fatalf("route=%+v", route)
	}
}

func TestCLIOverridesEnvironmentAndYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  address: :4200\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadWithOverrides(path, map[string]string{"GOFEATHERROUTE_ADDR": ":4300"}, Overrides{Address: ":4400"})
	if err != nil {
		t.Fatal(err)
	}
	if config.Server.Address != ":4400" {
		t.Fatalf("address = %q", config.Server.Address)
	}
}

func TestCLIConfigFileOverridesEnvironmentConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cli.yaml")
	if err := os.WriteFile(path, []byte("server:\n  address: :4500\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadFromEnvironmentWith(Overrides{ConfigFile: path})
	if err != nil {
		t.Fatal(err)
	}
	if config.Server.Address != ":4500" {
		t.Fatalf("address = %q", config.Server.Address)
	}
}

func TestLoadRejectsInvalidLimits(t *testing.T) {
	_, err := Load("", map[string]string{"GOFEATHERROUTE_MAX_BODY_BYTES": "0"})
	if err == nil {
		t.Fatal("expected invalid limit error")
	}
}

func TestLoadRejectsMalformedNumericEnvironment(t *testing.T) {
	_, err := Load("", map[string]string{"GOFEATHERROUTE_MAX_BODY_BYTES": "not-a-number"})
	if err == nil {
		t.Fatal("expected malformed numeric environment error")
	}
}

func TestLoadEmbeddingConcurrencyOverride(t *testing.T) {
	config, err := Load("", map[string]string{"GOFEATHERROUTE_MAX_CONCURRENT_EMBEDDINGS": "3"})
	if err != nil {
		t.Fatal(err)
	}
	if config.Server.MaxConcurrentEmbeddings != 3 {
		t.Fatalf("embedding concurrency = %d", config.Server.MaxConcurrentEmbeddings)
	}
}

func TestLoadSystemOneConcurrencyAndCapabilityConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte(`server:
  max_concurrent_systemone: 3
providers:
  typesafe:
    base_url: https://api.typesafe.ai/v1
    api_key_env: TYPESAFE_API_KEY
    capabilities: [systemone]
routes:
  jev-latest: typesafe
`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, map[string]string{"TYPESAFE_API_KEY": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Server.MaxConcurrentSystemOne != 3 || !Supports(loaded.Providers["typesafe"].Capabilities, "systemone") {
		t.Fatalf("config = %+v", loaded)
	}
	if Supports(nil, "systemone") || Supports(nil, "structured") || !Supports(nil, "chat") {
		t.Fatal("legacy capability defaults are incorrect")
	}
	if !Supports([]string{"structured"}, "structured") {
		t.Fatal("explicit structured capability was not honored")
	}
}

func TestLoadRejectsUnknownProviderCapability(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte("providers:\n  fake:\n    base_url: https://example.com/v1\n    api_key_env: FAKE_API_KEY\n    capabilities: [unknown]\nroutes:\n  test-model: fake\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, map[string]string{"FAKE_API_KEY": "test"}); err == nil || !strings.Contains(err.Error(), "unsupported capability") {
		t.Fatalf("error = %v", err)
	}
}

func TestEnvironmentExample(t *testing.T) {
	data, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, name := range []string{
		"GOFEATHERROUTE_CONFIG_FILE",
		"GOFEATHERROUTE_ADDR",
		"GOFEATHERROUTE_PPROF_ADDR",
		"GOFEATHERROUTE_LOG_LEVEL",
		"GOFEATHERROUTE_REQUEST_TIMEOUT",
		"GOFEATHERROUTE_STREAM_IDLE_TIMEOUT",
		"GOFEATHERROUTE_MAX_BODY_BYTES",
		"GOFEATHERROUTE_MAX_RESPONSE_BYTES",
		"GOFEATHERROUTE_MAX_CONCURRENT_REQUESTS",
		"GOFEATHERROUTE_MAX_CONCURRENT_EMBEDDINGS",
		"GOFEATHERROUTE_MAX_CONCURRENT_STREAMS",
		"GOFEATHERROUTE_MAX_CONCURRENT_SYSTEMONE",
		"GOFEATHERROUTE_API_KEY",
		"OPENAI_API_KEY",
		"DEEPSEEK_API_KEY",
		"OLLAMA_API_KEY",
		"OLLAMA_API_BASE",
		"OLLAMA_CHAT_MODEL",
		"OLLAMA_EMBEDDING_MODEL",
	} {
		if !strings.Contains(content, name+"=") {
			t.Fatalf(".env.example missing %s", name)
		}
	}
}

func TestHTTPProviderRequiresExplicitBenchmarkOptIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte("providers:\n  fake:\n    base_url: http://fake-provider:8080/v1\n    api_key_env: FAKE_API_KEY\nroutes:\n  test-model: fake\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, map[string]string{"FAKE_API_KEY": "test"}); err == nil {
		t.Fatal("expected HTTP provider configuration to fail without benchmark opt-in")
	}
	config, err := Load(path, map[string]string{
		"FAKE_API_KEY":                       "test",
		"GOFEATHERROUTE_ALLOW_INSECURE_HTTP": "true",
	})
	if err != nil {
		t.Fatalf("expected benchmark HTTP provider to load: %v", err)
	}
	if !config.AllowInsecureHTTP {
		t.Fatal("expected benchmark HTTP opt-in to be enabled")
	}
}
