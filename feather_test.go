package feather

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewMountsGatewayHandlerWithConfiguredAuthentication(t *testing.T) {
	gateway, err := New(Options{Environment: map[string]string{
		"GOFEATHERROUTE_API_KEY": "host-key",
	}})
	if err != nil {
		t.Fatal(err)
	}

	health := httptest.NewRecorder()
	gateway.Handler().ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("health status = %d, want %d", health.Code, http.StatusOK)
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	unauthorized := httptest.NewRecorder()
	gateway.Handler().ServeHTTP(unauthorized, request)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d", unauthorized.Code, http.StatusUnauthorized)
	}

	request.Header.Set("Authorization", "Bearer host-key")
	authorized := httptest.NewRecorder()
	gateway.Handler().ServeHTTP(authorized, request)
	if authorized.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d, want %d", authorized.Code, http.StatusOK)
	}
}

func TestGatewayDirectChatUsesGatewayValidation(t *testing.T) {
	gateway, err := New(Options{Environment: map[string]string{
		"GOFEATHERROUTE_API_KEY": "host-key",
	}})
	if err != nil {
		t.Fatal(err)
	}

	response, err := gateway.Chat(context.Background(), ChatRequest{
		Messages: json.RawMessage(`[{"role":"user","content":"hello"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("direct chat status = %d, want %d: %s", response.StatusCode, http.StatusBadRequest, response.Body)
	}
}

func TestGatewayDirectOperations(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v1/chat/completions":
			requestBody, _ := io.ReadAll(request.Body)
			content := `"hello"`
			if bytes.Contains(requestBody, []byte(`"response_format"`)) {
				content = `"{\"allowed\":true}"`
			}
			_, _ = io.WriteString(response, `{"id":"fixture","object":"chat.completion","model":"chat-model","choices":[{"index":0,"message":{"role":"assistant","content":`+content+`},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		case "/v1/embeddings":
			_, _ = io.WriteString(response, `{"object":"list","model":"embedding-model","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)
		case "/v1/systemone":
			_, _ = io.WriteString(response, `{"model":"jev-model","answers":{"sensitive":{"type":"noul","noul":0.5}},"usage":{"input_tokens":1,"output_tokens":2}}`)
		default:
			http.NotFound(response, request)
		}
	}))
	defer provider.Close()

	configPath := filepath.Join(t.TempDir(), "gateway.yaml")
	config := "server:\n  address: \":4000\"\nproviders:\n  fake:\n    base_url: \"" + provider.URL + "/v1\"\n    api_key_env: FAKE_API_KEY\n    capabilities: [chat, embeddings, systemone, structured]\nmodel_list:\n  - model_name: chat-model\n    provider: fake\n    upstream_model: chat-model\n  - model_name: embedding-model\n    provider: fake\n    upstream_model: embedding-model\n  - model_name: jev-model\n    provider: fake\n    upstream_model: jev-model\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway, err := New(Options{ConfigPath: configPath, Environment: map[string]string{
		"GOFEATHERROUTE_API_KEY":             "gateway-key",
		"GOFEATHERROUTE_ALLOW_INSECURE_HTTP": "true",
		"FAKE_API_KEY":                       "provider-key",
	}})
	if err != nil {
		t.Fatal(err)
	}

	chat, err := gateway.Chat(context.Background(), ChatRequest{
		Model: "chat-model", Messages: json.RawMessage(`[{"role":"user","content":"hello"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var chatResult ChatCompletionResponse
	if err := chat.Decode(&chatResult); err != nil || chatResult.Choices[0].Message.Content != "hello" {
		t.Fatalf("chat result=%+v err=%v", chatResult, err)
	}

	embeddings, err := gateway.Embeddings(context.Background(), EmbeddingRequest{
		Model: "embedding-model", Input: json.RawMessage(`"hello"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var embeddingResult EmbeddingResponse
	if err := embeddings.Decode(&embeddingResult); err != nil || len(embeddingResult.Data) != 1 {
		t.Fatalf("embedding result=%+v err=%v", embeddingResult, err)
	}

	decision, err := gateway.SystemOne(context.Background(), SystemOneRequest{
		Model: "jev-model", State: json.RawMessage(`{"text":"hello"}`),
		Questions: map[string]SystemOneQuestion{
			"sensitive": {Type: "noul", Instructions: json.RawMessage(`"Is this sensitive?"`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var nativeResult SystemOneResponse
	if err := decision.Decode(&nativeResult); err != nil || len(nativeResult.Answers) != 1 {
		t.Fatalf("native decision=%+v err=%v", nativeResult, err)
	}

	structured, err := gateway.StructuredDecision(context.Background(), StructuredDecisionRequest{
		Mode:  "structured",
		Model: "chat-model",
		Input: json.RawMessage(`{"text":"hello"}`),
		Schema: json.RawMessage(`{"type":"object","properties":{"allowed":{"type":"boolean"}},` +
			`"required":["allowed"],"additionalProperties":false}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var structuredResult StructuredDecisionResponse
	if err := structured.Decode(&structuredResult); err != nil || structuredResult.Mode != "structured" {
		t.Fatalf("structured decision=%+v err=%v", structuredResult, err)
	}
}

func TestMarshalRequestPreservesExtraFieldsAndRejectsInvalidJSON(t *testing.T) {
	request := ChatRequest{
		Model:    "test-model",
		Messages: json.RawMessage(`[]`),
		Extra:    map[string]json.RawMessage{"temperature": json.RawMessage(`0.2`)},
	}
	body, err := marshalRequest(request, request.Extra)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["temperature"]) != "0.2" {
		t.Fatalf("temperature = %s, want 0.2", fields["temperature"])
	}

	_, err = marshalRequest(ChatRequest{Model: "test-model"}, map[string]json.RawMessage{
		"invalid": json.RawMessage(`not-json`),
	})
	if err == nil {
		t.Fatal("marshalRequest accepted invalid extra JSON")
	}
}

func TestGatewayStreamForwardsSSEAndClosesCleanly(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/chat/completions" {
			t.Errorf("provider path = %q", request.URL.Path)
		}
		response.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(response, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()

	configPath := filepath.Join(t.TempDir(), "gateway.yaml")
	config := "server:\n  address: \":4000\"\nproviders:\n  fake:\n    base_url: \"" + provider.URL + "/v1\"\n    api_key_env: FAKE_API_KEY\nmodel_list:\n  - model_name: test-model\n    provider: fake\n    upstream_model: test-model\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway, err := New(Options{ConfigPath: configPath, Environment: map[string]string{
		"GOFEATHERROUTE_API_KEY":             "gateway-key",
		"GOFEATHERROUTE_ALLOW_INSECURE_HTTP": "true",
		"FAKE_API_KEY":                       "provider-key",
	}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}

	stream, err := gateway.Stream(context.Background(), ChatRequest{
		Model: "test-model", Messages: json.RawMessage(`[{"role":"user","content":"hello"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d", stream.StatusCode)
	}
	body, err := io.ReadAll(stream.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "[DONE]") {
		t.Fatalf("stream body = %s", body)
	}
}

func BenchmarkGatewayChatPath(b *testing.B) {
	provider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(response, `{"id":"fixture","object":"chat.completion","model":"fixture-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer provider.Close()

	configPath := filepath.Join(b.TempDir(), "gateway.yaml")
	config := "server:\n  address: \":4000\"\nproviders:\n  fake:\n    base_url: \"" + provider.URL + "/v1\"\n    api_key_env: FAKE_API_KEY\nmodel_list:\n  - model_name: fixture-model\n    provider: fake\n    upstream_model: fixture-model\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		b.Fatal(err)
	}
	gateway, err := New(Options{ConfigPath: configPath, Environment: map[string]string{
		"GOFEATHERROUTE_API_KEY":             "gateway-key",
		"GOFEATHERROUTE_ALLOW_INSECURE_HTTP": "true",
		"FAKE_API_KEY":                       "provider-key",
	}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		b.Fatal(err)
	}
	httpGateway := httptest.NewServer(gateway.Handler())
	defer httpGateway.Close()

	chatRequest := ChatRequest{
		Model:    "fixture-model",
		Messages: json.RawMessage(`[{"role":"user","content":"hello"}]`),
	}
	httpBody := []byte(`{"model":"fixture-model","messages":[{"role":"user","content":"hello"}]}`)

	b.Run("embedded", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			response, err := gateway.Chat(context.Background(), chatRequest)
			if err != nil {
				b.Fatal(err)
			}
			if response.StatusCode != http.StatusOK {
				b.Fatalf("gateway returned HTTP %d: %s", response.StatusCode, response.Body)
			}
		}
	})

	b.Run("local-http", func(b *testing.B) {
		client := httpGateway.Client()
		b.ReportAllocs()
		for b.Loop() {
			request, err := http.NewRequest(http.MethodPost, httpGateway.URL+"/v1/chat/completions", bytes.NewReader(httpBody))
			if err != nil {
				b.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer gateway-key")
			request.Header.Set("Content-Type", "application/json")
			response, err := client.Do(request)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := io.Copy(io.Discard, response.Body); err != nil {
				b.Fatal(err)
			}
			if err := response.Body.Close(); err != nil {
				b.Fatal(err)
			}
			if response.StatusCode != http.StatusOK {
				b.Fatalf("gateway returned HTTP %d", response.StatusCode)
			}
		}
	})
}
