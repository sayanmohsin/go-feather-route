package router

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayanmohsin/go-feather-route/internal/config"
)

func TestChatProxiesNonStreamingRequest(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/chat/completions" {
			t.Fatalf("provider request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer provider-secret" {
			t.Fatal("provider authorization was not forwarded")
		}
		if request.Header.Get("X-Request-ID") != "request-123" {
			t.Fatalf("request id = %q", request.Header.Get("X-Request-ID"))
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != `{"model":"test-model","messages":[],"response_format":{"type":"json_object"}}` {
			t.Fatalf("provider body = %s", body)
		}
		response.Header().Set("Content-Type", "application/json")
		response.Header().Set("X-Request-ID", "provider-id")
		response.Header().Set("X-RateLimit-Limit", "10")
		_, _ = response.Write([]byte(`{"id":"chatcmpl_test","choices":[]}`))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Auth:      config.AuthConfig{APIKey: "gateway-secret"},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	server := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer server.Close()

	request := httptest.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", strings.NewReader(`{"model":"test-model","messages":[],"response_format":{"type":"json_object"}}`))
	request.Header.Set("Authorization", "Bearer gateway-secret")
	request.Header.Set("X-Request-ID", "request-123")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Config.Handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "chatcmpl_test") {
		t.Fatalf("body = %s", response.Body.String())
	}
	if response.Header().Get("Server") != "Go-Feather-Route" || response.Header().Get("X-Go-Feather-Route") != "go-feather-route" || response.Header().Get("X-Request-ID") != "request-123" {
		t.Fatalf("gateway headers = server=%q marker=%q request-id=%q", response.Header().Get("Server"), response.Header().Get("X-Go-Feather-Route"), response.Header().Get("X-Request-ID"))
	}
	if response.Header().Get("X-RateLimit-Limit") != "10" {
		t.Fatalf("rate limit header = %q", response.Header().Get("X-RateLimit-Limit"))
	}
}

func TestSystemOneProxiesValidatedTypedRequest(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/systemone" {
			t.Fatalf("provider path = %q", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer provider-secret" {
			t.Fatalf("provider authorization = %q", request.Header.Get("Authorization"))
		}
		if request.Header.Get("X-Request-ID") != "systemone-request" {
			t.Fatalf("provider request id = %q", request.Header.Get("X-Request-ID"))
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), `"state":{"table":"orders"}`) {
			t.Fatalf("provider body = %s", body)
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"model":"jev-test","answers":{"kind":{"type":"choice","choice":"entity","confidence":0.9,"probabilities":{"entity":0.9,"event":0.1}},"sensitive":{"type":"noul","noul":0.02}},"usage":{"input_tokens":11,"output_tokens":4}}`))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 4096, MaxConcurrentRequests: 1, MaxConcurrentSystemOne: 1},
		Auth:   config.AuthConfig{APIKey: "gateway-secret"},
		Providers: map[string]config.ProviderConfig{
			"typesafe": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret", Capabilities: []string{"systemone"}},
		},
		Routes: map[string]string{"jev-test": "typesafe"},
	}
	server := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/systemone", strings.NewReader(`{"model":"jev-test","state":{"table":"orders"},"questions":{"kind":{"type":"choice","criteria":{"entity":null,"event":null}},"sensitive":{"type":"noul"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer gateway-secret")
	request.Header.Set("X-Request-ID", "systemone-request")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"input_tokens":11`) {
		t.Fatalf("status=%d body=%s", response.StatusCode, body)
	}
	metrics, err := server.Client().Get(server.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = metrics.Body.Close() }()
	metricsBody, err := io.ReadAll(metrics.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(metricsBody), `provider="typesafe",model="jev-test"`) {
		t.Fatalf("typed route metric missing: %s", metricsBody)
	}
}

func TestStructuredDecisionValidatesOutputAndReportsModeProvider(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/chat/completions" {
			t.Fatalf("provider path = %q", request.URL.Path)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), `"type":"json_schema"`) || !strings.Contains(string(body), `"strict":true`) {
			t.Fatalf("request did not require structured output: %s", body)
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"model":"provider-model","choices":[{"message":{"content":"{\"allowed\":true}"}}],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 4096, MaxConcurrentSystemOne: 1},
		Auth:   config.AuthConfig{APIKey: "gateway-secret"},
		Providers: map[string]config.ProviderConfig{
			"chat-model": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret", Capabilities: []string{"structured"}},
		},
		Routes: map[string]string{"test-model": "chat-model"},
	}
	server := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/decisions", strings.NewReader(`{"mode":"structured","model":"test-model","input":{"task":"classify"},"schema":{"type":"object","required":["allowed"],"properties":{"allowed":{"type":"boolean"}},"additionalProperties":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer gateway-secret")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"mode":"structured"`) || !strings.Contains(string(body), `"provider":"chat-model"`) || !strings.Contains(string(body), `"result":{"allowed":true}`) {
		t.Fatalf("status=%d body=%s", response.StatusCode, body)
	}
}

func TestStructuredDecisionUsesCombinedActiveDecisionCounter(t *testing.T) {
	providerEntered := make(chan struct{}, 1)
	providerRelease := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		providerEntered <- struct{}{}
		<-providerRelease
		_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"ok\":true}"}}]}`))
	}))
	defer provider.Close()

	server := NewServer(config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 4096},
		Providers: map[string]config.ProviderConfig{
			"structured": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret", Capabilities: []string{"structured"}},
		},
		Routes: map[string]string{"test-model": "structured"},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	requestDone := make(chan int, 1)
	go func() {
		request := httptest.NewRequest(http.MethodPost, "/v1/decisions", strings.NewReader(`{"mode":"structured","model":"test-model","input":{},"schema":{"type":"object","properties":{"ok":{"type":"boolean"}}}}`))
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		requestDone <- response.Code
	}()

	select {
	case <-providerEntered:
	case <-time.After(time.Second):
		close(providerRelease)
		t.Fatal("structured decision did not reach provider")
	}
	if got := server.activeDecisions.Load(); got != 1 {
		t.Fatalf("active decisions = %d, want 1", got)
	}
	if got := server.activeSystemOne.Load(); got != 0 {
		t.Fatalf("active native System One requests = %d, want 0", got)
	}
	close(providerRelease)
	if status := <-requestDone; status != http.StatusOK {
		t.Fatalf("structured decision status = %d", status)
	}
}

func TestStructuredDecisionRejectsUnsupportedProviderAndInvalidOutput(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"allowed\":\"yes\"}"}}]}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 4096},
		Auth:   config.AuthConfig{APIKey: "gateway-secret"},
		Providers: map[string]config.ProviderConfig{
			"chat-only":  {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"},
			"structured": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret", Capabilities: []string{"structured"}},
		},
		Routes: map[string]string{"plain-model": "chat-only", "schema-model": "structured"},
	}
	server := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer server.Close()

	call := func(model string) (int, []byte) {
		t.Helper()
		request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/decisions", strings.NewReader(`{"mode":"structured","model":"`+model+`","input":{},"schema":{"type":"object","required":["allowed"],"properties":{"allowed":{"type":"boolean"}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer gateway-secret")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		if closeErr := response.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, body
	}
	unsupported, _ := call("plain-model")
	if unsupported != http.StatusBadRequest {
		t.Fatalf("unsupported status = %d", unsupported)
	}
	invalid, body := call("schema-model")
	if invalid != http.StatusBadGateway || strings.Contains(string(body), "yes") {
		t.Fatalf("invalid output status=%d body=%s", invalid, body)
	}
}

func TestSystemOneRejectsOversizedProviderResponse(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"model":"jev-test","answers":{"x":{"type":"noul","noul":0.5}},"usage":{"input_tokens":1,"output_tokens":1},"padding":"too-large"}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 32, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{
			"typesafe": {BaseURL: provider.URL, APIKey: "provider-secret", Capabilities: []string{"systemone"}},
		},
		Routes: map[string]string{"jev-test": "typesafe"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(`{"model":"jev-test","state":null,"questions":{"x":{"type":"noul"}}}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "exceeded configured limit") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestSystemOneQueueRespectsRequestTimeout(t *testing.T) {
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: 30 * time.Millisecond, MaxBodyBytes: 4096, MaxConcurrentSystemOne: 1},
		Providers: map[string]config.ProviderConfig{
			"typesafe": {BaseURL: "https://provider.example/v1", APIKey: "provider-secret", Capabilities: []string{"systemone"}},
		},
		Routes: map[string]string{"jev-test": "typesafe"},
	}
	server := NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	server.systemOneSemaphore <- struct{}{}
	request := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(`{"model":"jev-test","state":null,"questions":{"x":{"type":"noul"}}}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusRequestTimeout {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestSystemOneDoesNotExposeInvalidProviderAnswer(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"model":"m","answers":{"x":{"type":"choice","choice":"provider-private-value","confidence":1,"probabilities":{"ok":1}}},"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 4096},
		Providers: map[string]config.ProviderConfig{
			"typesafe": {BaseURL: provider.URL, APIKey: "provider-secret", Capabilities: []string{"systemone"}},
		},
		Routes: map[string]string{"jev-test": "typesafe"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(`{"model":"jev-test","state":null,"questions":{"x":{"type":"choice","criteria":{"ok":null}}}}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadGateway || strings.Contains(response.Body.String(), "provider-private-value") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestSystemOneDoesNotUseConfiguredFallback(t *testing.T) {
	var primaryCalls, fallbackCalls int
	primary := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		primaryCalls++
		response.Header().Set("Retry-After", "2")
		response.WriteHeader(http.StatusServiceUnavailable)
		_, _ = response.Write([]byte(`{"error":{"message":"provider-secret"}}`))
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		fallbackCalls++
		_, _ = response.Write([]byte(`{"model":"fallback","answers":{},"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer fallback.Close()

	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 4096, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{
			"primary":  {BaseURL: primary.URL, APIKey: "primary", Capabilities: []string{"systemone"}},
			"fallback": {BaseURL: fallback.URL, APIKey: "fallback", Capabilities: []string{"systemone"}},
		},
		ModelList: []config.ModelRoute{{ModelName: "jev-test", Provider: "primary", Fallbacks: []string{"fallback"}}},
		Routes:    map[string]string{"jev-test": "primary"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(`{"model":"jev-test","state":null,"questions":{"x":{"type":"noul"}}}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || primaryCalls != 1 || fallbackCalls != 0 {
		t.Fatalf("status=%d primary=%d fallback=%d body=%s", response.Code, primaryCalls, fallbackCalls, response.Body.String())
	}
	if response.Header().Get("Retry-After") != "2" {
		t.Fatalf("retry-after header = %q", response.Header().Get("Retry-After"))
	}
	if strings.Contains(response.Body.String(), "provider-secret") {
		t.Fatal("provider error body leaked")
	}
}

func TestSystemOneUsesDedicatedConcurrencyLimit(t *testing.T) {
	var active, maximum atomic.Int32
	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	releaseSecond := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		current := active.Add(1)
		for {
			previous := maximum.Load()
			if current <= previous || maximum.CompareAndSwap(previous, current) {
				break
			}
		}
		defer active.Add(-1)
		if request.Header.Get("X-Request-ID") == "first" {
			close(firstStarted)
			<-releaseFirst
		} else {
			close(secondStarted)
			<-releaseSecond
		}
		_, _ = response.Write([]byte(`{"model":"jev-test","answers":{"x":{"type":"noul","noul":0.5}},"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 4096, MaxResponseBytes: 4096, MaxConcurrentRequests: 2, MaxConcurrentSystemOne: 1},
		Providers: map[string]config.ProviderConfig{
			"typesafe": {BaseURL: provider.URL, APIKey: "provider-secret", Capabilities: []string{"systemone"}},
		},
		Routes: map[string]string{"jev-test": "typesafe"},
	}
	server := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer server.Close()

	request := func(id string) *http.Request {
		request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/systemone", strings.NewReader(`{"model":"jev-test","state":null,"questions":{"x":{"type":"noul"}}}`))
		if err != nil {
			panic(err)
		}
		request.Header.Set("X-Request-ID", id)
		return request
	}
	firstDone := make(chan struct{})
	go func() {
		if response, err := server.Client().Do(request("first")); err == nil {
			_ = response.Body.Close()
		}
		close(firstDone)
	}()
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("first typed request did not start")
	}
	secondDone := make(chan struct{})
	go func() {
		if response, err := server.Client().Do(request("second")); err == nil {
			_ = response.Body.Close()
		}
		close(secondDone)
	}()
	select {
	case <-secondStarted:
		t.Fatal("second typed request bypassed concurrency limit")
	case <-time.After(50 * time.Millisecond):
	}
	if maximum.Load() != 1 {
		t.Fatalf("maximum concurrent requests = %d", maximum.Load())
	}
	close(releaseFirst)
	<-firstDone
	select {
	case <-secondStarted:
	case <-time.After(time.Second):
		t.Fatal("second typed request did not start")
	}
	close(releaseSecond)
	<-secondDone
}

func TestChatRequiresAuthentication(t *testing.T) {
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Auth:   config.AuthConfig{APIKey: "gateway-secret"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model"}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestChatPreservesProviderErrorBodyAndStatus(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		response.Header().Set("Retry-After", "3")
		response.WriteHeader(http.StatusTooManyRequests)
		_, _ = response.Write([]byte(`{"error":{"message":"provider quota","type":"rate_limit_error"}}`))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model","messages":[]}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Retry-After") != "3" || !strings.Contains(response.Body.String(), "provider quota") {
		t.Fatalf("provider error was not preserved: headers=%v body=%s", response.Header(), response.Body.String())
	}
}

func TestChatUsesOrderedFallbackAfterRetryableStatus(t *testing.T) {
	var primaryCalls, fallbackCalls int
	primary := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		primaryCalls++
		response.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		fallbackCalls++
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"id":"fallback","choices":[]}`))
	}))
	defer fallback.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"primary": {BaseURL: primary.URL, APIKey: "primary"}, "fallback": {BaseURL: fallback.URL, APIKey: "fallback"}},
		ModelList: []config.ModelRoute{{ModelName: "test-model", Provider: "primary", Fallbacks: []string{"fallback"}}},
		Routes:    map[string]string{"test-model": "primary"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model","messages":[]}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "fallback") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if primaryCalls != 2 || fallbackCalls != 1 {
		t.Fatalf("calls primary=%d fallback=%d", primaryCalls, fallbackCalls)
	}
}

func TestEmbeddingsPreserveProviderErrorBodyAndStatus(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		response.WriteHeader(http.StatusBadRequest)
		_, _ = response.Write([]byte(`{"error":{"message":"invalid input","type":"invalid_request_error"}}`))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"embedding-test": "openai"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"embedding-test","input":["hello"]}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid input") {
		t.Fatalf("provider error was not preserved: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestEmbeddingsProxiesBatchRequestAndUsage(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/embeddings" {
			t.Fatalf("provider request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer provider-secret" {
			t.Fatal("provider authorization was not forwarded")
		}
		if request.Header.Get("X-Request-ID") != "embedding-request" {
			t.Fatalf("request id = %q", request.Header.Get("X-Request-ID"))
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"object":"list","data":[{"index":0,"embedding":[1,0]},{"index":1,"embedding":[0,1]}],"model":"embedding-test","usage":{"prompt_tokens":8,"total_tokens":8}}`))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Auth:      config.AuthConfig{APIKey: "gateway-secret"},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"embedding-test": "openai"},
	}
	server := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer server.Close()

	request := httptest.NewRequest(http.MethodPost, server.URL+"/v1/embeddings", strings.NewReader(`{"model":"embedding-test","input":["first","second"]}`))
	request.Header.Set("Authorization", "Bearer gateway-secret")
	request.Header.Set("X-Request-ID", "embedding-request")
	response := httptest.NewRecorder()
	server.Config.Handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"total_tokens":8`) {
		t.Fatalf("body = %s", response.Body.String())
	}
}

func TestEmbeddingResponseValidationRejectsInvalidVectors(t *testing.T) {
	request := []byte(`{"model":"embedding-test","input":["first","second"]}`)
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{name: "missing vector", response: `{"data":[{"index":0,"embedding":[1,0]}]}`, want: "returned 1 embeddings"},
		{name: "duplicate index", response: `{"data":[{"index":0,"embedding":[1,0]},{"index":0,"embedding":[0,1]}]}`, want: "duplicate"},
		{name: "inconsistent dimensions", response: `{"data":[{"index":0,"embedding":[1,0]},{"index":1,"embedding":[0]}]}`, want: "inconsistent"},
		{name: "non-finite value", response: `{"data":[{"index":0,"embedding":[1e999]},{"index":1,"embedding":[0,1]}]}`, want: "invalid embedding data"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateEmbeddingResponse(request, []byte(test.response))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestEmbeddingResponseValidationAcceptsSingleInput(t *testing.T) {
	err := validateEmbeddingResponse(
		[]byte(`{"model":"embedding-test","input":"hello"}`),
		[]byte(`{"object":"list","data":[{"index":0,"embedding":[1,0]}]}`),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestOversizedProviderResponseReturnsGatewayError(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"id":"chat","choices":[],"padding":"this response is too large"}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxResponseBytes: 16, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL, APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model","messages":[]}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "exceeded configured limit") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestChatStreamsProviderResponse(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "text/event-stream")
		response.WriteHeader(http.StatusOK)
		flusher := response.(http.Flusher)
		_, _ = response.Write([]byte(": keep-alive\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
		flusher.Flush()
		_, _ = response.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1,\"total_tokens\":3}}\n\ndata: [DONE]\n\n"))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	handler := NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model","stream":true,"messages":[]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	if response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type = %q", response.Header().Get("Content-Type"))
	}
	if response.Header().Get("Cache-Control") != "no-cache, no-transform" || response.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream headers = cache=%q buffering=%q", response.Header().Get("Cache-Control"), response.Header().Get("X-Accel-Buffering"))
	}
	if !strings.Contains(response.Body.String(), ": keep-alive") || !strings.Contains(response.Body.String(), `"total_tokens":3`) || !strings.Contains(response.Body.String(), "[DONE]") {
		t.Fatalf("body = %s", response.Body.String())
	}
}

func TestChatMarksStreamWithoutDoneAsAborted(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "text/event-stream")
		response.WriteHeader(http.StatusOK)
		_, _ = response.Write([]byte("data: {\"choices\":[]}" + "\n\n"))
	}))
	defer provider.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, StreamIdleTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	server := NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model","stream":true,"messages":[]}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "choices") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	metrics := httptest.NewRecorder()
	server.Handler().ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/status", nil))
	if !strings.Contains(metrics.Body.String(), `"streams_completed":0`) || !strings.Contains(metrics.Body.String(), `"streams_aborted":1`) {
		t.Fatalf("status metrics = %s", metrics.Body.String())
	}
}

func TestRequestBodyLimitReturnsOpenAIError(t *testing.T) {
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 8, MaxConcurrentRequests: 1},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model"}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge || !strings.Contains(response.Body.String(), "go_feather_route_error") {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestEmbeddingsPreserveBatchOrdering(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"object":"list","data":[{"index":1,"embedding":[0,1]},{"index":0,"embedding":[1,0]}],"model":"embedding-test"}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"embedding-test": "openai"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"embedding-test","input":["first","second"]}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	if strings.Index(body, `"index":0`) < strings.Index(body, `"index":1`) {
		return
	}
	t.Fatalf("provider response was not passed through with its indexes: %s", body)
}

func TestOrderedEmbeddingResponseIsForwardedWithoutReencoding(t *testing.T) {
	responseBody := `{"object":"list","data":[{"index":0,"embedding":[1,0]},{"index":1,"embedding":[0,1]}],"model":"embedding-test","usage":{"prompt_tokens":2,"total_tokens":2}}`
	if normalized, err := normalizeEmbeddingResponse([]byte(`{"model":"embedding-test","input":["first","second"]}`), []byte(responseBody)); err != nil {
		t.Fatal(err)
	} else if string(normalized) != responseBody {
		t.Fatalf("ordered response was re-encoded: %s", normalized)
	}
}

func TestEmbeddingLimitDoesNotBlockChat(t *testing.T) {
	chatStarted := make(chan struct{})
	embeddingStarted := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/embeddings" {
			close(embeddingStarted)
			<-chatStarted
			_, _ = response.Write([]byte(`{"object":"list","data":[{"index":0,"embedding":[1]}]}`))
			return
		}
		close(chatStarted)
		_, _ = response.Write([]byte(`{"id":"chat","choices":[]}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxResponseBytes: 1024, MaxConcurrentRequests: 1, MaxConcurrentEmbeddings: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"chat-model": "openai", "embedding-model": "openai"},
	}
	server := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer server.Close()
	client := server.Client()
	embeddingDone := make(chan error, 1)
	go func() {
		request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/embeddings", strings.NewReader(`{"model":"embedding-model","input":"hello"}`))
		request.Header.Set("Authorization", "Bearer provider-secret")
		response, err := client.Do(request)
		if response != nil {
			_ = response.Body.Close()
		}
		embeddingDone <- err
	}()
	select {
	case <-embeddingStarted:
	case <-time.After(time.Second):
		t.Fatal("embedding request did not reach provider")
	}
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", strings.NewReader(`{"model":"chat-model","messages":[]}`))
	request.Header.Set("Authorization", "Bearer provider-secret")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d", response.StatusCode)
	}
	if err := <-embeddingDone; err != nil {
		t.Fatal(err)
	}
}

func TestOperationalEndpoints(t *testing.T) {
	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: "https://api.openai.com/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	handler := NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()
	for _, test := range []struct {
		path       string
		wantStatus int
	}{
		{path: "/health/live", wantStatus: http.StatusOK},
		{path: "/health/liveliness", wantStatus: http.StatusOK},
		{path: "/ready", wantStatus: http.StatusOK},
		{path: "/status", wantStatus: http.StatusOK},
		{path: "/status/models/test-model", wantStatus: http.StatusOK},
		{path: "/metrics", wantStatus: http.StatusOK},
	} {
		t.Run(test.path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestReadinessReportsMissingProviderCredentials(t *testing.T) {
	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: "https://api.openai.com/v1"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	request := httptest.NewRequest(http.MethodGet, "/ready", nil)
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestGatewayGeneratesRequestID(t *testing.T) {
	cfg := config.Config{Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1}}
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	requestID := response.Header().Get("X-Request-ID")
	if len(requestID) != 32 || !isSafeRequestID(requestID) {
		t.Fatalf("generated request id = %q", requestID)
	}
	if response.Header().Get("Server") != "Go-Feather-Route" {
		t.Fatalf("server header = %q", response.Header().Get("Server"))
	}
	if response.Header().Get("X-Go-Feather-Route") != "go-feather-route" {
		t.Fatalf("gateway marker = %q", response.Header().Get("X-Go-Feather-Route"))
	}
}

func TestMetricsAccountForUnauthorizedRequests(t *testing.T) {
	cfg := config.Config{
		Server: config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Auth:   config.AuthConfig{APIKey: "gateway-secret"},
	}
	handler := NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}
	metrics := httptest.NewRecorder()
	handler.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(metrics.Body.String(), "go_feather_route_errors_total 1") {
		t.Fatalf("metrics = %s", metrics.Body.String())
	}
	if !strings.Contains(metrics.Body.String(), "go_feather_route_auth_failures_total 1") {
		t.Fatalf("auth metrics = %s", metrics.Body.String())
	}
	if !strings.Contains(metrics.Body.String(), "go_feather_route_upstream_duration_milliseconds_total") || !strings.Contains(metrics.Body.String(), "go_feather_route_first_byte_milliseconds_total") {
		t.Fatalf("latency metrics = %s", metrics.Body.String())
	}
}

func TestMetricsExposeProviderAndModelLabels(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"id":"chat","choices":[]}`))
	}))
	defer provider.Close()
	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	server := NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model","messages":[]}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	metrics := httptest.NewRecorder()
	server.Handler().ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(metrics.Body.String(), `go_feather_route_upstream_requests_total{provider="openai",model="test-model"} 1`) {
		t.Fatalf("metrics = %s", metrics.Body.String())
	}
}

func TestStreamingCancellationReachesProvider(t *testing.T) {
	providerCanceled := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "text/event-stream")
		response.WriteHeader(http.StatusOK)
		_, _ = response.Write([]byte(`data: {"choices":[]}` + "\n\n"))
		response.(http.Flusher).Flush()
		<-request.Context().Done()
		close(providerCanceled)
	}))
	defer provider.Close()

	cfg := config.Config{
		Server:    config.ServerConfig{RequestTimeout: 5 * time.Second, MaxBodyBytes: 1024, MaxConcurrentRequests: 1},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	gateway := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	defer gateway.Close()

	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, gateway.URL+"/v1/chat/completions", strings.NewReader(`{"model":"test-model","stream":true,"messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	_ = response.Body.Close()

	select {
	case <-providerCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("provider request was not canceled")
	}
}

func TestStreamingIdleTimeoutStopsStalledProvider(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "text/event-stream")
		response.WriteHeader(http.StatusOK)
		response.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
	}))
	defer provider.Close()

	cfg := config.Config{
		Server: config.ServerConfig{
			RequestTimeout:        time.Second,
			StreamIdleTimeout:     10 * time.Millisecond,
			MaxBodyBytes:          1024,
			MaxConcurrentRequests: 1,
			MaxConcurrentStreams:  1,
		},
		Providers: map[string]config.ProviderConfig{"openai": {BaseURL: provider.URL + "/v1", APIKey: "provider-secret"}},
		Routes:    map[string]string{"test-model": "openai"},
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"test-model","stream":true,"messages":[]}`))
	response := httptest.NewRecorder()
	NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
}
