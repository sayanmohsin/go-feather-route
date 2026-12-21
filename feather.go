// Package feather embeds a Go Feather Route gateway into a Go HTTP server.
package feather

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/sayanmohsin/go-feather-route/internal/config"
	"github.com/sayanmohsin/go-feather-route/internal/router"
)

// Options selects the gateway configuration used by New.
//
// When Environment is nil, New reads the process environment. ConfigPath may
// point to the same YAML configuration file used by the standalone gateway.
type Options struct {
	ConfigPath  string
	Environment map[string]string
	Logger      *slog.Logger
}

// Gateway is an in-process HTTP handler for Go Feather Route operations.
// The host application owns the listener and its TLS and shutdown policy.
type Gateway struct {
	handler http.Handler
	apiKey  string
}

// Response is a completed JSON operation response from the gateway.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// APIError is the gateway's stable error envelope plus the HTTP status code.
type APIError struct {
	StatusCode int
	Type       string
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("go-feather-route: %s (HTTP %d)", e.Message, e.StatusCode)
}

// Err returns a typed APIError for an unsuccessful gateway response.
func (response Response) Err() error {
	if response.StatusCode < http.StatusBadRequest {
		return nil
	}
	var envelope struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body, &envelope); err != nil || envelope.Error.Message == "" {
		return &APIError{StatusCode: response.StatusCode, Message: http.StatusText(response.StatusCode)}
	}
	return &APIError{StatusCode: response.StatusCode, Type: envelope.Error.Type, Message: envelope.Error.Message}
}

// ChatRequest is the typed core of an OpenAI-compatible chat request. Add
// provider-specific fields through Extra; they are forwarded unchanged.
type ChatRequest struct {
	Model     string                     `json:"model"`
	Messages  json.RawMessage            `json:"messages"`
	MaxTokens int                        `json:"max_tokens,omitempty"`
	Extra     map[string]json.RawMessage `json:"-"`
}

// ChatCompletionResponse is the common OpenAI-compatible chat response shape.
// Provider-specific fields remain available through Response.Body.
type ChatCompletionResponse struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created,omitempty"`
	Model   string       `json:"model"`
	Choices []ChatChoice `json:"choices"`
	Usage   ChatUsage    `json:"usage,omitempty"`
}

// ChatChoice contains one chat completion choice.
type ChatChoice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason string      `json:"finish_reason,omitempty"`
}

// ChatMessage contains a chat response message.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatUsage contains OpenAI-compatible token usage counts.
type ChatUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// EmbeddingRequest is the typed core of an embeddings request.
type EmbeddingRequest struct {
	Model string                     `json:"model"`
	Input json.RawMessage            `json:"input"`
	Extra map[string]json.RawMessage `json:"-"`
}

// EmbeddingResponse is the common OpenAI-compatible embedding response shape.
// Provider-specific fields remain available through Response.Body.
type EmbeddingResponse struct {
	Object string          `json:"object"`
	Data   []EmbeddingData `json:"data"`
	Model  string          `json:"model"`
	Usage  EmbeddingUsage  `json:"usage,omitempty"`
}

// EmbeddingData contains one indexed embedding vector.
type EmbeddingData struct {
	Object    string    `json:"object"`
	Index     int       `json:"index"`
	Embedding []float64 `json:"embedding"`
}

// EmbeddingUsage contains the provider's embedding token counts.
type EmbeddingUsage struct {
	PromptTokens int `json:"prompt_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

// SystemOneRequest asks a native typed-decision provider to evaluate named
// questions against JSON state.
type SystemOneRequest struct {
	Model     string                       `json:"model"`
	State     json.RawMessage              `json:"state"`
	Questions map[string]SystemOneQuestion `json:"questions"`
}

// SystemOneQuestion describes a supported native decision question.
type SystemOneQuestion struct {
	Type         string          `json:"type"`
	Instructions json.RawMessage `json:"instructions,omitempty"`
	Criteria     json.RawMessage `json:"criteria,omitempty"`
}

// SystemOneUsage contains native decision token counts.
type SystemOneUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// SystemOneResponse is the unchanged native provider decision envelope.
type SystemOneResponse struct {
	Model   string                     `json:"model"`
	Answers map[string]json.RawMessage `json:"answers"`
	Usage   SystemOneUsage             `json:"usage"`
}

// StructuredDecisionResponse identifies a schema-validated chat decision.
type StructuredDecisionResponse struct {
	Mode     string          `json:"mode"`
	Provider string          `json:"provider"`
	Model    string          `json:"model"`
	Result   json.RawMessage `json:"result"`
	Usage    json.RawMessage `json:"usage,omitempty"`
}

// StructuredDecisionRequest explicitly selects chat-model JSON Schema output.
// Input and Schema must each contain valid JSON.
type StructuredDecisionRequest struct {
	Mode   string          `json:"mode"`
	Model  string          `json:"model"`
	Input  json.RawMessage `json:"input"`
	Schema json.RawMessage `json:"schema"`
}

// Stream exposes the status, headers, and body of a streaming chat response.
// Call Close when the consumer stops reading to cancel upstream work.
type Stream struct {
	StatusCode int
	Header     http.Header
	Body       io.ReadCloser
}

// Close stops reading the stream and cancels the upstream request.
func (stream *Stream) Close() error {
	return stream.Body.Close()
}

type pipeResponseWriter struct {
	header    http.Header
	writer    *io.PipeWriter
	ready     chan struct{}
	readyOnce sync.Once
	mu        sync.Mutex
	status    int
}

func (w *pipeResponseWriter) Header() http.Header { return w.header }

func (w *pipeResponseWriter) WriteHeader(status int) {
	w.mu.Lock()
	if w.status == 0 {
		w.status = status
	}
	w.mu.Unlock()
	w.readyOnce.Do(func() { close(w.ready) })
}

func (w *pipeResponseWriter) Write(body []byte) (int, error) {
	w.mu.Lock()
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.mu.Unlock()
	w.readyOnce.Do(func() { close(w.ready) })
	return w.writer.Write(body)
}

func (w *pipeResponseWriter) Flush() {
	w.mu.Lock()
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.mu.Unlock()
	w.readyOnce.Do(func() { close(w.ready) })
}

func (w *pipeResponseWriter) result() (int, http.Header) {
	w.mu.Lock()
	defer w.mu.Unlock()
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	return status, w.header.Clone()
}

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (body cancelReadCloser) Close() error {
	body.cancel()
	return body.ReadCloser.Close()
}

// New loads and validates gateway configuration and constructs an in-process
// handler. Mount Handler on the host application's mux; no extra listener is
// started. The configured gateway bearer key remains required for API routes.
func New(options Options) (*Gateway, error) {
	env := options.Environment
	if env == nil {
		env = make(map[string]string)
		for _, item := range os.Environ() {
			key, value, ok := strings.Cut(item, "=")
			if ok {
				env[key] = value
			}
		}
	}
	configuration, err := config.Load(options.ConfigPath, env)
	if err != nil {
		return nil, err
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(os.Stderr, nil))
	}
	server := router.NewServer(configuration, logger)
	return &Gateway{handler: server.Handler(), apiKey: configuration.Auth.APIKey}, nil
}

// Handler returns the gateway routes for mounting on an application mux.
func (g *Gateway) Handler() http.Handler {
	return g.handler
}

// Chat sends one non-streaming chat request through the same bounded router
// used by Handler. Use Stream for streaming requests.
func (g *Gateway) Chat(ctx context.Context, input ChatRequest) (Response, error) {
	if input.Messages == nil {
		return Response{}, errors.New("chat messages are required")
	}
	if _, streaming := input.Extra["stream"]; streaming {
		return Response{}, errors.New("use Stream for streaming chat requests")
	}
	body, err := marshalRequest(input, input.Extra)
	if err != nil {
		return Response{}, err
	}
	return g.jsonOperation(ctx, "/v1/chat/completions", body)
}

// Embeddings sends one embeddings request through the same bounded router
// used by Handler.
func (g *Gateway) Embeddings(ctx context.Context, input EmbeddingRequest) (Response, error) {
	if input.Input == nil {
		return Response{}, errors.New("embedding input is required")
	}
	body, err := marshalRequest(input, input.Extra)
	if err != nil {
		return Response{}, err
	}
	return g.jsonOperation(ctx, "/v1/embeddings", body)
}

// SystemOne sends a native typed-decision request. The provider must have the
// explicit systemone capability configured.
func (g *Gateway) SystemOne(ctx context.Context, input SystemOneRequest) (Response, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return Response{}, err
	}
	return g.jsonOperation(ctx, "/v1/systemone", body)
}

// Decode decodes a successful response body into the supplied destination.
// It returns the structured gateway error when the response status is not 2xx.
func (response Response) Decode(destination any) error {
	if err := response.Err(); err != nil {
		return err
	}
	if err := json.Unmarshal(response.Body, destination); err != nil {
		return fmt.Errorf("decode go-feather-route response: %w", err)
	}
	return nil
}

// StructuredDecision sends an explicit structured-mode request to a provider
// configured with the structured capability and validates the result against
// the supplied JSON Schema.
func (g *Gateway) StructuredDecision(ctx context.Context, input StructuredDecisionRequest) (Response, error) {
	if input.Mode != "structured" {
		return Response{}, errors.New("decision mode must be explicitly set to structured")
	}
	body, err := json.Marshal(input)
	if err != nil {
		return Response{}, err
	}
	return g.jsonOperation(ctx, "/v1/decisions", body)
}

// Stream opens a streaming chat request. Closing the returned body cancels
// the request context and releases the gateway's stream slot.
func (g *Gateway) Stream(ctx context.Context, input ChatRequest) (*Stream, error) {
	if input.Messages == nil {
		return nil, errors.New("chat messages are required")
	}
	extra := make(map[string]json.RawMessage, len(input.Extra)+1)
	for key, value := range input.Extra {
		extra[key] = value
	}
	extra["stream"] = json.RawMessage("true")
	body, err := marshalRequest(input, extra)
	if err != nil {
		return nil, err
	}
	streamContext, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	responseWriter := &pipeResponseWriter{header: make(http.Header), writer: writer, ready: make(chan struct{})}
	request, err := http.NewRequestWithContext(streamContext, http.MethodPost, "http://go-feather-route/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		cancel()
		_ = reader.Close()
		_ = writer.Close()
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	if g.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+g.apiKey)
	}
	go func() {
		defer func() {
			responseWriter.readyOnce.Do(func() { close(responseWriter.ready) })
			_ = writer.Close()
		}()
		g.handler.ServeHTTP(responseWriter, request)
	}()
	select {
	case <-responseWriter.ready:
		status, header := responseWriter.result()
		return &Stream{StatusCode: status, Header: header, Body: cancelReadCloser{ReadCloser: reader, cancel: cancel}}, nil
	case <-streamContext.Done():
		cancel()
		_ = reader.Close()
		return nil, streamContext.Err()
	}
}

func (g *Gateway) jsonOperation(ctx context.Context, path string, body []byte) (Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://go-feather-route"+path, bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	if g.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+g.apiKey)
	}
	response := &bufferedResponseWriter{header: make(http.Header)}
	g.handler.ServeHTTP(response, request)
	return Response{StatusCode: response.status, Header: response.header, Body: response.body.Bytes()}, nil
}

type bufferedResponseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *bufferedResponseWriter) Header() http.Header { return w.header }

func (w *bufferedResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *bufferedResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(body)
}

func marshalRequest(core any, extra map[string]json.RawMessage) ([]byte, error) {
	body, err := json.Marshal(core)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	for key, value := range extra {
		if key == "" || !json.Valid(value) {
			return nil, fmt.Errorf("extra request field %q must contain valid JSON", key)
		}
		if _, reserved := fields[key]; reserved {
			return nil, fmt.Errorf("extra request field %q conflicts with a typed field", key)
		}
		fields[key] = value
	}
	return json.Marshal(fields)
}
