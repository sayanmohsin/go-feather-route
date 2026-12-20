package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func TestOllamaClientMapsAliasesAndDisablesThinking(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "qwen3:4b" {
			t.Fatalf("model = %v", body["model"])
		}
		if body["think"] != false {
			t.Fatalf("think = %v", body["think"])
		}
		if _, ok := body["reasoning_effort"]; ok {
			t.Fatal("reasoning_effort should be translated for Ollama")
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"id":"ollama","choices":[]}`))
	}))
	defer server.Close()

	client := NewClient("ollama", server.URL, "ollama", server.Client())
	client.Kind = "ollama"
	client.ModelAliases = map[string]string{"ollama-qwen3": "qwen3:4b"}
	result, err := client.Chat(context.Background(), []byte(`{"model":"ollama-qwen3","messages":[],"reasoning_effort":"none"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
}

func TestOllamaClientMapsEmbeddingAlias(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "nomic-embed-text" {
			t.Fatalf("model = %v", body["model"])
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()

	client := NewClient("ollama", server.URL, "ollama", server.Client())
	client.Kind = "ollama"
	client.ModelAliases = map[string]string{"ollama-nomic-embed": "nomic-embed-text"}
	result, err := client.Embedding(context.Background(), []byte(`{"model":"ollama-nomic-embed","input":["hello"]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
}

func TestClientStripsProviderQualifiedModelBeforeForwarding(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "deepseek-reasoner" {
			t.Fatalf("model=%v", body["model"])
		}
		_, _ = response.Write([]byte(`{"id":"chat","choices":[]}`))
	}))
	defer server.Close()

	client := NewClient("deepseek", server.URL, "secret", server.Client())
	result, err := client.Chat(context.Background(), []byte(`{"model":"deepseek/deepseek-reasoner","messages":[]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
}

func TestClientStripsProviderQualifiedEmbeddingModelBeforeForwarding(t *testing.T) {
	client := Client{Name: "deepseek", ModelAliases: map[string]string{}}
	prepared, err := client.prepareModelBody([]byte(`{"model":"deepseek/text-embedding-3-small","input":"hello"}`))
	if err != nil {
		t.Fatalf("prepare model body: %v", err)
	}
	if got := string(prepared); !strings.Contains(got, `"model":"text-embedding-3-small"`) {
		t.Fatalf("expected provider prefix to be removed, got %s", got)
	}
}

func TestClientRetriesRetryableNonStreamingResponse(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts == 1 {
			response.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = response.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	client := Client{Name: "test", BaseURL: server.URL, APIKey: "secret", HTTPClient: server.Client()}
	result, err := client.Chat(context.Background(), []byte(`{"model":"test"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
	if attempts != 2 || result.StatusCode != http.StatusOK {
		t.Fatalf("attempts=%d status=%d", attempts, result.StatusCode)
	}
}

func TestClientRetriesEmbeddingResponse(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/embeddings" {
			t.Fatalf("path = %q", request.URL.Path)
		}
		attempts++
		if attempts == 1 {
			response.WriteHeader(http.StatusBadGateway)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"object":"list","data":[],"usage":{"prompt_tokens":3,"total_tokens":3}}`))
	}))
	defer server.Close()

	client := Client{Name: "test", BaseURL: server.URL + "/v1", APIKey: "secret", HTTPClient: server.Client()}
	result, err := client.Embedding(context.Background(), []byte(`{"model":"embedding-test","input":["hello"]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
	if attempts != 2 || result.StatusCode != http.StatusOK {
		t.Fatalf("attempts=%d status=%d", attempts, result.StatusCode)
	}
}

func TestSystemOneForwardsTypedRequestWithoutRetry(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		attempts++
		if request.URL.Path != "/v1/systemone" {
			t.Fatalf("path = %q", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer secret" {
			t.Fatalf("authorization = %q", request.Header.Get("Authorization"))
		}
		if request.Header.Get("X-Request-ID") != "typed-request" {
			t.Fatalf("request id = %q", request.Header.Get("X-Request-ID"))
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "upstream-jev" {
			t.Fatalf("model = %v", body["model"])
		}
		_, _ = response.Write([]byte(`{"model":"upstream-jev","answers":{"kind":{"type":"choice","choice":"entity","confidence":1,"probabilities":{"entity":1}}},"usage":{"input_tokens":2,"output_tokens":1}}`))
	}))
	defer server.Close()

	client := NewClient("typesafe", server.URL+"/v1", "secret", server.Client())
	client.ModelAliases = map[string]string{"jev-latest": "upstream-jev"}
	ctx := WithRequestID(context.Background(), "typed-request")
	result, err := client.SystemOne(ctx, []byte(`{"model":"jev-latest","state":null,"questions":{"kind":{"type":"choice","criteria":{"entity":null}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
	if attempts != 1 || result.Attempts != 1 || result.StatusCode != http.StatusOK {
		t.Fatalf("attempts=%d response_attempts=%d status=%d", attempts, result.Attempts, result.StatusCode)
	}
}

func TestSystemOneDoesNotReplayAmbiguousFailure(t *testing.T) {
	var attempts atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		hijack, ok := response.(http.Hijacker)
		if !ok {
			t.Fatal("test server does not support hijacking")
		}
		connection, _, err := hijack.Hijack()
		if err != nil {
			t.Fatal(err)
		}
		_ = connection.Close()
	}))
	defer server.Close()

	client := Client{Name: "typesafe", BaseURL: server.URL, APIKey: "secret", HTTPClient: server.Client()}
	if _, err := client.SystemOne(context.Background(), []byte(`{"model":"jev-test","state":null,"questions":{"x":{"type":"noul"}}}`)); err == nil {
		t.Fatal("expected transport failure")
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts=%d", attempts.Load())
	}
}

func TestSystemOneHonorsCancellationAndTimeoutWithoutRetry(t *testing.T) {
	var attempts atomic.Int64
	started := make(chan struct{})
	client := NewClient("typesafe", "https://provider.example/v1", "secret", &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if attempts.Add(1) == 1 {
			close(started)
		}
		<-request.Context().Done()
		return nil, request.Context().Err()
	})})
	body := []byte(`{"model":"jev-test","state":null,"questions":{"x":{"type":"noul"}}}`)

	canceled, cancel := context.WithCancel(context.Background())
	canceledResult := make(chan error, 1)
	go func() {
		_, err := client.SystemOne(canceled, body)
		canceledResult <- err
	}()
	<-started
	cancel()
	if err := <-canceledResult; err == nil {
		t.Fatal("expected cancellation error")
	}
	if attempts.Load() != 1 {
		t.Fatalf("canceled request made %d upstream attempts", attempts.Load())
	}

	beforeTimeout := attempts.Load()
	timedOut, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if _, err := client.SystemOne(timedOut, body); err == nil {
		t.Fatal("expected timeout error")
	}
	if attempts.Load()-beforeTimeout != 1 {
		t.Fatalf("timed out request made %d upstream attempts", attempts.Load()-beforeTimeout)
	}
}

func TestClientDoesNotReplayAfterTransportFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		hijack, ok := response.(http.Hijacker)
		if !ok {
			t.Fatal("test server does not support hijacking")
		}
		connection, _, err := hijack.Hijack()
		if err != nil {
			t.Fatal(err)
		}
		_ = connection.Close()
	}))
	defer server.Close()

	client := Client{Name: "test", BaseURL: server.URL, APIKey: "secret", HTTPClient: server.Client()}
	if _, err := client.Chat(context.Background(), []byte(`{"model":"test"}`), false); err == nil {
		t.Fatal("expected transport failure")
	}
}

func TestClientDoesNotRetryStreaming(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		attempts++
		response.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	client := Client{Name: "test", BaseURL: server.URL, APIKey: "secret", HTTPClient: server.Client()}
	result, err := client.Chat(context.Background(), []byte(`{"model":"test","stream":true}`), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
	if attempts != 1 || result.StatusCode != http.StatusBadGateway {
		t.Fatalf("attempts=%d status=%d", attempts, result.StatusCode)
	}
}

func TestClientDoesNotRetryStreamingAfterOutputBegins(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		attempts++
		response.Header().Set("Content-Type", "text/event-stream")
		response.WriteHeader(http.StatusInternalServerError)
		_, _ = response.Write([]byte("data: {\"error\":\"partial\"}\n\n"))
	}))
	defer server.Close()

	client := Client{Name: "test", BaseURL: server.URL, APIKey: "secret", HTTPClient: server.Client()}
	result, err := client.Chat(context.Background(), []byte(`{"model":"test","stream":true}`), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
	if attempts != 1 || result.StatusCode != http.StatusInternalServerError {
		t.Fatalf("attempts=%d status=%d", attempts, result.StatusCode)
	}
}

func TestClientRequiresAPIKey(t *testing.T) {
	client := Client{Name: "test", BaseURL: "https://example.com", HTTPClient: http.DefaultClient}
	_, err := client.Chat(context.Background(), nil, false)
	if err == nil || !strings.Contains(err.Error(), "API key is empty") {
		t.Fatalf("error = %v", err)
	}
}

func TestClientHonorsContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_ = request
		time.Sleep(100 * time.Millisecond)
		response.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := Client{Name: "test", BaseURL: server.URL, APIKey: "secret", HTTPClient: server.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	result, err := client.Chat(ctx, []byte(`{"model":"test"}`), true)
	if result.Body != nil {
		_, _ = io.Copy(io.Discard, result.Body)
		_ = result.Body.Close()
	}
	if err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestClientReportsConnectionTiming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	client := Client{Name: "test", BaseURL: server.URL, APIKey: "secret", HTTPClient: NewHTTPClient()}
	result, err := client.Chat(context.Background(), []byte(`{"model":"test"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Body.Close() }()
	if result.FirstResponseDuration <= 0 {
		t.Fatal("expected first response timing")
	}
}
