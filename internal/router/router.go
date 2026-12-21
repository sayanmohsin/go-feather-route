// Package router exposes the OpenAI-compatible HTTP gateway.
package router

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sayanmohsin/go-feather-route/internal/config"
	"github.com/sayanmohsin/go-feather-route/internal/contract"
	"github.com/sayanmohsin/go-feather-route/internal/gateway"
	"github.com/sayanmohsin/go-feather-route/internal/provider"
	"github.com/sayanmohsin/go-feather-route/internal/usage"
)

// Server routes authenticated client requests to configured providers.
type Server struct {
	config             config.Config
	routes             gateway.Routes
	providers          map[string]provider.ClientAPI
	providerCooldown   map[string]time.Time
	providerFailures   map[string]int
	routeMu            sync.Mutex
	semaphore          chan struct{}
	embeddingSemaphore chan struct{}
	systemOneSemaphore chan struct{}
	streamSemaphore    chan struct{}
	logger             *slog.Logger
	usageReporter      usage.Reporter
	requests           atomic.Uint64
	errors             atomic.Uint64
	active             atomic.Int64
	activeChat         atomic.Int64
	activeEmbeddings   atomic.Int64
	activeSystemOne    atomic.Int64
	activeDecisions    atomic.Int64
	activeStreams      atomic.Int64
	streamsTotal       atomic.Uint64
	streamCompleted    atomic.Uint64
	streamAborted      atomic.Uint64
	authFailures       atomic.Uint64
	limitRejections    atomic.Uint64
	cancellations      atomic.Uint64
	providerErrors     atomic.Uint64
	retries            atomic.Uint64
	bytes              atomic.Uint64
	durationMs         atomic.Uint64
	upstreamMs         atomic.Uint64
	firstByteMs        atomic.Uint64
	firstResponseMs    atomic.Uint64
	selectionMs        atomic.Uint64
	connectionMs       atomic.Uint64
	streamMs           atomic.Uint64
	retryReasons       map[string]*atomic.Uint64
	requestHistogram   durationHistogram
	upstreamHistogram  durationHistogram
	firstByteHistogram durationHistogram
	streamHistogram    durationHistogram
	routeStats         map[routeKey]*routeMetric
}

type routeKey struct {
	provider string
	model    string
}

type routeMetric struct {
	requests atomic.Uint64
	errors   atomic.Uint64
	retries  atomic.Uint64
	statuses map[int]*atomic.Uint64
}

const maxMetricLabelLength = 64

func boundedMetricLabel(value string) string {
	if value == "" || len(value) > maxMetricLabelLength {
		return "other"
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') &&
			(character < '0' || character > '9') && character != '_' && character != '-' && character != '.' && character != ':' {
			return "other"
		}
	}
	return value
}

func safeLogValue(value string) string {
	if len(value) > maxMetricLabelLength {
		value = value[:maxMetricLabelLength]
	}
	return strings.Map(func(character rune) rune {
		if character == '\n' || character == '\r' || character == '\t' {
			return ' '
		}
		if character < 0x20 || character == 0x7f {
			return -1
		}
		return character
	}, value)
}

var durationBucketsMilliseconds = [...]uint64{1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000}

type durationHistogram struct {
	buckets [len(durationBucketsMilliseconds) + 1]atomic.Uint64
	count   atomic.Uint64
	sum     atomic.Uint64
}

func (h *durationHistogram) observe(duration time.Duration) {
	if duration < 0 {
		return
	}
	milliseconds := uint64(duration / time.Millisecond) // #nosec G115 -- duration is non-negative and bounded by process lifetime.
	h.count.Add(1)
	h.sum.Add(milliseconds)
	for index, boundary := range durationBucketsMilliseconds {
		if milliseconds <= boundary {
			h.buckets[index].Add(1)
			return
		}
	}
	h.buckets[len(durationBucketsMilliseconds)].Add(1)
}

// NewServer constructs a router server from validated configuration.
func NewServer(cfg config.Config, logger *slog.Logger) *Server {
	if cfg.Server.MaxConcurrentRequests <= 0 {
		cfg.Server.MaxConcurrentRequests = 16
	}
	if cfg.Server.MaxConcurrentStreams <= 0 {
		cfg.Server.MaxConcurrentStreams = 4
	}
	if cfg.Server.MaxConcurrentEmbeddings <= 0 {
		cfg.Server.MaxConcurrentEmbeddings = 2
	}
	if cfg.Server.MaxConcurrentSystemOne <= 0 {
		cfg.Server.MaxConcurrentSystemOne = 2
	}
	if cfg.Server.MaxResponseBytes <= 0 {
		cfg.Server.MaxResponseBytes = 8 << 20
	}
	if cfg.Server.StreamIdleTimeout <= 0 {
		cfg.Server.StreamIdleTimeout = 30 * time.Second
	}
	httpClient := provider.NewHTTPClient()
	providers := make(map[string]provider.ClientAPI, len(cfg.Providers))
	for name, item := range cfg.Providers {
		client := provider.NewClient(name, item.BaseURL, item.APIKey, httpClient)
		client.Kind = item.Kind
		client.ModelAliases = item.ModelAliases
		providers[name] = client
	}
	rules := make([]gateway.Rule, 0, len(cfg.RouteRules))
	for _, rule := range cfg.RouteRules {
		rules = append(rules, gateway.Rule{Match: rule.Match, Provider: rule.Provider})
	}
	return &Server{
		config:             cfg,
		routes:             gateway.NewRoutesWithRules(cfg.Routes, rules),
		providers:          providers,
		providerCooldown:   make(map[string]time.Time),
		providerFailures:   make(map[string]int),
		semaphore:          make(chan struct{}, cfg.Server.MaxConcurrentRequests),
		embeddingSemaphore: make(chan struct{}, cfg.Server.MaxConcurrentEmbeddings),
		systemOneSemaphore: make(chan struct{}, cfg.Server.MaxConcurrentSystemOne),
		streamSemaphore:    make(chan struct{}, cfg.Server.MaxConcurrentStreams),
		logger:             logger,
		usageReporter:      usage.Reporter{Endpoint: cfg.Usage.Endpoint, APIKey: cfg.Usage.APIKey, Timeout: cfg.Usage.Timeout},
		routeStats:         make(map[routeKey]*routeMetric),
		retryReasons:       make(map[string]*atomic.Uint64),
	}
}

// Handler returns the HTTP handler for the gateway endpoints.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", s.health)
	mux.HandleFunc("GET /health/liveliness", s.health)
	mux.HandleFunc("GET /ready", s.ready)
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("GET /status/models", s.models)
	mux.HandleFunc("GET /status/models/{model}", s.modelStatus)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("POST /v1/chat/completions", s.chat)
	mux.HandleFunc("POST /v1/embeddings", s.embeddings)
	mux.HandleFunc("POST /v1/systemone", s.systemOne)
	mux.HandleFunc("POST /v1/decisions", s.structuredDecision)
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		started := time.Now()
		tracked := &metricsResponseWriter{ResponseWriter: response}
		s.active.Add(1)
		defer func() {
			duration := time.Since(started)
			s.active.Add(-1)
			s.requests.Add(1)
			if tracked.statusCode >= http.StatusBadRequest {
				s.errors.Add(1)
			}
			if tracked.bytes > 0 {
				s.bytes.Add(uint64(tracked.bytes)) // #nosec G115 -- bytes is checked positive and uint64 has a wider positive range.
			}
			durationMs := duration.Milliseconds()
			if durationMs > 0 {
				s.durationMs.Add(uint64(durationMs)) // #nosec G115 -- duration is non-negative and bounded by the process lifetime.
			}
			s.requestHistogram.observe(duration)
			s.logger.Info("request", "method", request.Method, "path", request.URL.Path, "request_id", safeLogValue(request.Header.Get("X-Request-ID")), "status", tracked.statusCode, "bytes", tracked.bytes, "duration_ms", durationMs)
		}()
		requestID := requestID(request.Header.Get("X-Request-ID"))
		request.Header.Set("X-Request-ID", requestID)
		tracked.Header().Set("Server", "Go-Feather-Route")
		tracked.Header().Set("X-Go-Feather-Route", "go-feather-route")
		tracked.Header().Set("X-Request-ID", requestID)
		if !isPublicPath(request.URL.Path) && !s.authorized(request) {
			s.authFailures.Add(1)
			s.writeError(tracked, http.StatusUnauthorized, "invalid or missing bearer token")
			return
		}
		mux.ServeHTTP(tracked, request)
	})
}

func isPublicPath(path string) bool {
	return path == "/health/live" || path == "/health/liveliness" || path == "/ready" || path == "/status" || path == "/metrics"
}

func (s *Server) health(response http.ResponseWriter, _ *http.Request) {
	s.writeJSON(response, http.StatusOK, map[string]any{"object": "health", "status": "ok"})
}

func (s *Server) ready(response http.ResponseWriter, _ *http.Request) {
	ready := false
	for _, model := range s.routes.Models() {
		providerName, _ := s.routes.ProviderForModel(model)
		if providerConfig, ok := s.config.Providers[providerName]; ok && providerConfig.APIKey != "" && model != "" {
			ready = true
			break
		}
	}
	if !ready {
		s.writeJSON(response, http.StatusServiceUnavailable, map[string]any{"object": "ready", "status": "degraded", "reason": "no configured provider credentials"})
		return
	}
	s.writeJSON(response, http.StatusOK, map[string]any{"object": "ready", "status": "ready"})
}

func (s *Server) status(response http.ResponseWriter, _ *http.Request) {
	s.writeJSON(response, http.StatusOK, map[string]any{
		"object":                      "gateway_status",
		"status":                      "ok",
		"requests":                    s.requests.Load(),
		"errors":                      s.errors.Load(),
		"models":                      len(s.routes.Models()),
		"active":                      s.active.Load(),
		"active_chat":                 s.activeChat.Load(),
		"active_embeddings":           s.activeEmbeddings.Load(),
		"active_systemone":            s.activeSystemOne.Load(),
		"active_decisions":            s.activeDecisions.Load(),
		"streams":                     s.activeStreams.Load(),
		"streams_total":               s.streamsTotal.Load(),
		"streams_completed":           s.streamCompleted.Load(),
		"streams_aborted":             s.streamAborted.Load(),
		"auth_failures":               s.authFailures.Load(),
		"limit_rejections":            s.limitRejections.Load(),
		"cancellations":               s.cancellations.Load(),
		"provider_errors":             s.providerErrors.Load(),
		"retries":                     s.retries.Load(),
		"bytes":                       s.bytes.Load(),
		"duration_ms":                 s.durationMs.Load(),
		"upstream_ms":                 s.upstreamMs.Load(),
		"first_byte_ms":               s.firstByteMs.Load(),
		"provider_selection_ms":       s.selectionMs.Load(),
		"connection_establishment_ms": s.connectionMs.Load(),
		"first_response_ms":           s.firstResponseMs.Load(),
	})
}

func (s *Server) models(response http.ResponseWriter, _ *http.Request) {
	modelNames := s.routes.Models()
	data := make([]map[string]any, 0, len(modelNames))
	for _, model := range modelNames {
		providerName, _ := s.routes.ProviderForModel(model)
		data = append(data, map[string]any{"id": model, "object": "model", "owned_by": providerName})
	}
	s.writeJSON(response, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (s *Server) modelStatus(response http.ResponseWriter, request *http.Request) {
	model := request.PathValue("model")
	providerName, ok := s.routes.ProviderForModel(model)
	if !ok {
		s.writeError(response, http.StatusNotFound, fmt.Sprintf("model %q is not configured", model))
		return
	}
	providerConfig := s.config.Providers[providerName]
	status := "configured"
	if providerConfig.APIKey == "" {
		status = "missing_credentials"
	}
	s.writeJSON(response, http.StatusOK, map[string]any{"object": "model_status", "id": model, "provider": providerName, "status": status})
}

func (s *Server) metrics(response http.ResponseWriter, _ *http.Request) {
	response.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = fmt.Fprintf(response, "go_feather_route_requests_total %d\n", s.requests.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_errors_total %d\n", s.errors.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_models_total %d\n", len(s.config.Routes))
	_, _ = fmt.Fprintf(response, "go_feather_route_active_requests %d\n", s.active.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_active_chat_requests %d\n", s.activeChat.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_active_embeddings %d\n", s.activeEmbeddings.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_active_systemone %d\n", s.activeSystemOne.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_active_decisions %d\n", s.activeDecisions.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_active_streams %d\n", s.activeStreams.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_streams_total %d\n", s.streamsTotal.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_streams_completed_total %d\n", s.streamCompleted.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_streams_aborted_total %d\n", s.streamAborted.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_auth_failures_total %d\n", s.authFailures.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_limit_rejections_total %d\n", s.limitRejections.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_cancellations_total %d\n", s.cancellations.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_provider_errors_total %d\n", s.providerErrors.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_retries_total %d\n", s.retries.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_response_bytes_total %d\n", s.bytes.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_request_duration_milliseconds_total %d\n", s.durationMs.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_upstream_duration_milliseconds_total %d\n", s.upstreamMs.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_first_byte_milliseconds_total %d\n", s.firstByteMs.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_provider_selection_milliseconds_total %d\n", s.selectionMs.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_connection_establishment_milliseconds_total %d\n", s.connectionMs.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_first_response_milliseconds_total %d\n", s.firstResponseMs.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_stream_duration_milliseconds_total %d\n", s.streamMs.Load())
	s.writeHistogram(response, "request_duration_milliseconds", &s.requestHistogram)
	s.writeHistogram(response, "upstream_duration_milliseconds", &s.upstreamHistogram)
	s.writeHistogram(response, "first_byte_milliseconds", &s.firstByteHistogram)
	s.writeHistogram(response, "stream_duration_milliseconds", &s.streamHistogram)
	s.routeMu.Lock()
	for reason, metric := range s.retryReasons {
		_, _ = fmt.Fprintf(response, "go_feather_route_retries_by_reason_total{reason=\"%s\"} %d\n", escapeMetricLabel(reason), metric.Load())
	}
	defer s.routeMu.Unlock()
	for key, metric := range s.routeStats {
		labels := fmt.Sprintf(`provider="%s",model="%s"`, escapeMetricLabel(key.provider), escapeMetricLabel(key.model))
		_, _ = fmt.Fprintf(response, "go_feather_route_upstream_requests_total{%s} %d\n", labels, metric.requests.Load())
		_, _ = fmt.Fprintf(response, "go_feather_route_upstream_errors_total{%s} %d\n", labels, metric.errors.Load())
		_, _ = fmt.Fprintf(response, "go_feather_route_upstream_retries_total{%s} %d\n", labels, metric.retries.Load())
		for status, statusMetric := range metric.statuses {
			_, _ = fmt.Fprintf(response, "go_feather_route_upstream_status_total{%s,status=\"%d\"} %d\n", labels, status, statusMetric.Load())
		}
	}
}

func (s *Server) writeHistogram(response http.ResponseWriter, name string, histogram *durationHistogram) {
	var cumulative uint64
	for index, boundary := range durationBucketsMilliseconds {
		cumulative += histogram.buckets[index].Load()
		_, _ = fmt.Fprintf(response, "go_feather_route_%s_bucket{le=\"%d\"} %d\n", name, boundary, cumulative)
	}
	_, _ = fmt.Fprintf(response, "go_feather_route_%s_bucket{le=\"+Inf\"} %d\n", name, histogram.count.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_%s_sum %d\n", name, histogram.sum.Load())
	_, _ = fmt.Fprintf(response, "go_feather_route_%s_count %d\n", name, histogram.count.Load())
}

func escapeMetricLabel(value string) string {
	return strings.NewReplacer(`\\`, `\\\\`, `"`, `\\"`, "\n", `\\n`).Replace(value)
}

func (s *Server) chat(response http.ResponseWriter, request *http.Request) {
	s.activeChat.Add(1)
	defer s.activeChat.Add(-1)
	request.Body = http.MaxBytesReader(response, request.Body, s.config.Server.MaxBodyBytes)
	body, err := io.ReadAll(request.Body)
	if err != nil {
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestEntityTooLarge, "request body is too large or unreadable")
		return
	}
	envelope, err := contract.DecodeChatRequest(body)
	if err != nil {
		s.writeError(response, http.StatusBadRequest, err.Error())
		return
	}
	selectionStarted := time.Now()
	clients, err := s.clientsForCapability(envelope.Model, "chat", true)
	s.recordDuration(&s.selectionMs, time.Since(selectionStarted))
	if err != nil {
		s.writeError(response, http.StatusBadRequest, err.Error())
		return
	}
	concurrency := s.semaphore
	if envelope.Stream {
		concurrency = s.streamSemaphore
	}
	select {
	case concurrency <- struct{}{}:
		defer func() { <-concurrency }()
	case <-request.Context().Done():
		s.cancellations.Add(1)
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestTimeout, "request canceled")
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), s.config.Server.RequestTimeout)
	defer cancel()
	ctx = provider.WithRequestID(ctx, request.Header.Get("X-Request-ID"))
	upstreamStarted := time.Now()
	var upstream provider.Response
	var selectedClient provider.ClientAPI
	selectedIndex := 0
	for index, candidate := range clients {
		candidateResponse, candidateErr := candidate.Chat(ctx, body, envelope.Stream)
		if candidateErr != nil {
			err = candidateErr
			break
		}
		upstream = candidateResponse
		selectedClient = candidate
		selectedIndex = index
		if !retryableUpstreamStatus(candidateResponse.StatusCode) || index == len(clients)-1 {
			if candidateResponse.StatusCode < http.StatusBadRequest {
				s.markProviderSuccess(candidate.ProviderName())
			}
			break
		}
		_ = candidateResponse.Body.Close()
		s.markProviderFailure(candidate.ProviderName())
	}
	upstreamDuration := time.Since(upstreamStarted)
	s.recordDuration(&s.upstreamMs, upstreamDuration)
	s.upstreamHistogram.observe(upstreamDuration)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			s.cancellations.Add(1)
		}
		s.providerErrors.Add(1)
		s.writeError(response, http.StatusBadGateway, err.Error())
		return
	}
	defer func() { _ = upstream.Body.Close() }()
	s.recordDuration(&s.connectionMs, upstream.ConnectionDuration)
	s.recordDuration(&s.firstResponseMs, upstream.FirstResponseDuration)
	s.recordRouteMetric(selectedClient.ProviderName(), envelope.Model, upstream.StatusCode, upstream.Attempts)
	if envelope.Stream {
		s.activeStreams.Add(1)
		s.streamsTotal.Add(1)
		defer s.activeStreams.Add(-1)
	}
	s.retries.Add(retryCount(upstream.Attempts))
	if upstream.RetryReason != "" {
		s.recordRetryReason(upstream.RetryReason)
		s.providerErrors.Add(1)
	}
	if upstream.StatusCode >= http.StatusBadRequest {
		s.providerErrors.Add(1)
		s.copyUpstreamError(response, upstream)
		return
	}
	if envelope.Stream {
		streamStarted := time.Now()
		completed, firstByte, streamUsage := s.streamResponseWithUsage(response, upstream)
		streamDuration := time.Since(streamStarted)
		s.recordDuration(&s.streamMs, streamDuration)
		s.streamHistogram.observe(streamDuration)
		if firstByte > 0 {
			s.recordDuration(&s.firstByteMs, firstByte)
			s.firstByteHistogram.observe(firstByte)
		}
		if completed {
			s.streamCompleted.Add(1)
			s.reportUsage(request, selectedClient.ProviderName(), envelope.Model, streamUsage, upstreamDuration, upstream.Attempts, selectedIndex > 0)
		} else {
			s.streamAborted.Add(1)
			if request.Context().Err() != nil {
				s.cancellations.Add(1)
			}
		}
		return
	}
	responseBody, ok := readBounded(upstream.Body, s.config.Server.MaxResponseBytes)
	if !ok {
		s.writeError(response, http.StatusBadGateway, "upstream response exceeded configured limit")
		return
	}
	if err := contract.ValidateChatResponse(responseBody); err != nil {
		s.writeError(response, http.StatusBadGateway, err.Error())
		return
	}
	s.reportUsage(request, selectedClient.ProviderName(), envelope.Model, usage.ParseJSON(responseBody), upstreamDuration, upstream.Attempts, selectedIndex > 0)
	copyHeaders(response.Header(), upstream.Header)
	response.WriteHeader(upstream.StatusCode)
	_, _ = response.Write(responseBody)
}

func (s *Server) embeddings(response http.ResponseWriter, request *http.Request) {
	s.activeEmbeddings.Add(1)
	defer s.activeEmbeddings.Add(-1)
	request.Body = http.MaxBytesReader(response, request.Body, s.config.Server.MaxBodyBytes)
	body, err := io.ReadAll(request.Body)
	if err != nil {
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestEntityTooLarge, "request body is too large or unreadable")
		return
	}
	envelope, err := contract.DecodeEmbeddingRequest(body)
	if err != nil {
		s.writeError(response, http.StatusBadRequest, err.Error())
		return
	}
	selectionStarted := time.Now()
	clients, err := s.clientsForCapability(envelope.Model, "embeddings", true)
	s.recordDuration(&s.selectionMs, time.Since(selectionStarted))
	if err != nil {
		s.writeError(response, http.StatusBadRequest, err.Error())
		return
	}
	concurrency := s.embeddingSemaphore
	select {
	case concurrency <- struct{}{}:
		defer func() { <-concurrency }()
	case <-request.Context().Done():
		s.cancellations.Add(1)
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestTimeout, "request canceled")
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), s.config.Server.RequestTimeout)
	defer cancel()
	ctx = provider.WithRequestID(ctx, request.Header.Get("X-Request-ID"))
	upstreamStarted := time.Now()
	var upstream provider.Response
	var selectedClient provider.ClientAPI
	selectedIndex := 0
	for index, candidate := range clients {
		candidateResponse, candidateErr := candidate.Embedding(ctx, body)
		if candidateErr != nil {
			err = candidateErr
			break
		}
		upstream = candidateResponse
		selectedClient = candidate
		selectedIndex = index
		if !retryableUpstreamStatus(candidateResponse.StatusCode) || index == len(clients)-1 {
			if candidateResponse.StatusCode < http.StatusBadRequest {
				s.markProviderSuccess(candidate.ProviderName())
			}
			break
		}
		_ = candidateResponse.Body.Close()
		s.markProviderFailure(candidate.ProviderName())
	}
	upstreamDuration := time.Since(upstreamStarted)
	s.recordDuration(&s.upstreamMs, upstreamDuration)
	s.upstreamHistogram.observe(upstreamDuration)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			s.cancellations.Add(1)
		}
		s.providerErrors.Add(1)
		s.writeError(response, http.StatusBadGateway, err.Error())
		return
	}
	defer func() { _ = upstream.Body.Close() }()
	s.recordDuration(&s.connectionMs, upstream.ConnectionDuration)
	s.recordDuration(&s.firstResponseMs, upstream.FirstResponseDuration)
	s.recordRouteMetric(selectedClient.ProviderName(), envelope.Model, upstream.StatusCode, upstream.Attempts)
	s.retries.Add(retryCount(upstream.Attempts))
	if upstream.RetryReason != "" {
		s.recordRetryReason(upstream.RetryReason)
		s.providerErrors.Add(1)
	}
	if upstream.StatusCode >= http.StatusBadRequest {
		s.providerErrors.Add(1)
		s.copyUpstreamError(response, upstream)
		return
	}
	responseBody, ok := readBounded(upstream.Body, s.config.Server.MaxResponseBytes)
	if !ok {
		s.writeError(response, http.StatusBadGateway, "upstream response exceeded configured limit")
		return
	}
	responseBody, err = normalizeEmbeddingResponse(body, responseBody)
	if err != nil {
		s.writeError(response, http.StatusBadGateway, err.Error())
		return
	}
	s.reportUsage(request, selectedClient.ProviderName(), envelope.Model, usage.ParseJSON(responseBody), upstreamDuration, upstream.Attempts, selectedIndex > 0)
	copyHeaders(response.Header(), upstream.Header)
	response.WriteHeader(upstream.StatusCode)
	_, _ = response.Write(responseBody)
}

func (s *Server) systemOne(response http.ResponseWriter, request *http.Request) {
	s.activeSystemOne.Add(1)
	s.activeDecisions.Add(1)
	defer s.activeSystemOne.Add(-1)
	defer s.activeDecisions.Add(-1)
	request.Body = http.MaxBytesReader(response, request.Body, s.config.Server.MaxBodyBytes)
	body, err := io.ReadAll(request.Body)
	if err != nil {
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestEntityTooLarge, "request body is too large or unreadable")
		return
	}
	envelope, err := contract.DecodeSystemOneRequest(body)
	if err != nil {
		s.writeError(response, http.StatusBadRequest, err.Error())
		return
	}
	selectionStarted := time.Now()
	client, err := s.systemOneClientFor(envelope.Model)
	s.recordDuration(&s.selectionMs, time.Since(selectionStarted))
	if err != nil {
		s.writeError(response, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), s.config.Server.RequestTimeout)
	defer cancel()
	select {
	case s.systemOneSemaphore <- struct{}{}:
		defer func() { <-s.systemOneSemaphore }()
	case <-ctx.Done():
		s.cancellations.Add(1)
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestTimeout, "request canceled")
		return
	}
	ctx = provider.WithRequestID(ctx, request.Header.Get("X-Request-ID"))
	upstreamStarted := time.Now()
	upstream, err := client.SystemOne(ctx, body)
	upstreamDuration := time.Since(upstreamStarted)
	s.recordDuration(&s.upstreamMs, upstreamDuration)
	s.upstreamHistogram.observe(upstreamDuration)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			s.cancellations.Add(1)
		}
		s.providerErrors.Add(1)
		s.writeError(response, http.StatusBadGateway, "typed provider request failed")
		return
	}
	defer func() { _ = upstream.Body.Close() }()
	s.recordDuration(&s.connectionMs, upstream.ConnectionDuration)
	s.recordDuration(&s.firstResponseMs, upstream.FirstResponseDuration)
	s.recordRouteMetric(client.ProviderName(), envelope.Model, upstream.StatusCode, upstream.Attempts)
	if upstream.StatusCode >= http.StatusBadRequest {
		s.providerErrors.Add(1)
		_, _ = readBounded(upstream.Body, s.config.Server.MaxResponseBytes)
		copyHeaders(response.Header(), upstream.Header)
		s.writeError(response, upstream.StatusCode, "typed provider request failed")
		return
	}
	responseBody, ok := readBounded(upstream.Body, s.config.Server.MaxResponseBytes)
	if !ok {
		s.writeError(response, http.StatusBadGateway, "upstream response exceeded configured limit")
		return
	}
	validated, err := contract.ValidateSystemOneResponse(envelope, responseBody)
	if err != nil {
		s.providerErrors.Add(1)
		s.writeError(response, http.StatusBadGateway, "invalid typed provider response")
		return
	}
	s.reportUsage(request, client.ProviderName(), envelope.Model, contract.SystemOneUsageTokens(validated), upstreamDuration, upstream.Attempts, false)
	copyHeaders(response.Header(), upstream.Header)
	response.WriteHeader(upstream.StatusCode)
	_, _ = response.Write(responseBody)
}

func (s *Server) structuredDecision(response http.ResponseWriter, request *http.Request) {
	s.activeDecisions.Add(1)
	defer s.activeDecisions.Add(-1)
	request.Body = http.MaxBytesReader(response, request.Body, s.config.Server.MaxBodyBytes)
	body, err := io.ReadAll(request.Body)
	if err != nil {
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestEntityTooLarge, "request body is too large or unreadable")
		return
	}
	envelope, err := contract.DecodeStructuredDecisionRequest(body)
	if err != nil {
		s.writeError(response, http.StatusBadRequest, err.Error())
		return
	}
	selectionStarted := time.Now()
	clients, err := s.clientsForCapability(envelope.Model, "structured", false)
	s.recordDuration(&s.selectionMs, time.Since(selectionStarted))
	if err != nil || len(clients) == 0 {
		s.writeError(response, http.StatusBadRequest, "no configured provider supports structured decisions for this model")
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), s.config.Server.RequestTimeout)
	defer cancel()
	select {
	case s.systemOneSemaphore <- struct{}{}:
		defer func() { <-s.systemOneSemaphore }()
	case <-ctx.Done():
		s.cancellations.Add(1)
		s.limitRejections.Add(1)
		s.writeError(response, http.StatusRequestTimeout, "request timed out while waiting for a decision slot")
		return
	}
	ctx = provider.WithRequestID(ctx, request.Header.Get("X-Request-ID"))
	client := clients[0]
	chatBody, err := structuredChatRequest(envelope)
	if err != nil {
		s.writeError(response, http.StatusBadRequest, "structured decision request is invalid")
		return
	}
	upstreamStarted := time.Now()
	upstream, err := client.Chat(ctx, chatBody, false)
	upstreamDuration := time.Since(upstreamStarted)
	s.recordDuration(&s.upstreamMs, upstreamDuration)
	s.upstreamHistogram.observe(upstreamDuration)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			s.cancellations.Add(1)
		}
		s.providerErrors.Add(1)
		s.writeError(response, http.StatusBadGateway, "structured provider request failed")
		return
	}
	defer func() { _ = upstream.Body.Close() }()
	s.recordDuration(&s.connectionMs, upstream.ConnectionDuration)
	s.recordDuration(&s.firstResponseMs, upstream.FirstResponseDuration)
	s.recordRouteMetric(client.ProviderName(), envelope.Model, upstream.StatusCode, upstream.Attempts)
	s.retries.Add(retryCount(upstream.Attempts))
	if upstream.StatusCode >= http.StatusBadRequest {
		s.providerErrors.Add(1)
		_, _ = readBounded(upstream.Body, s.config.Server.MaxResponseBytes)
		s.writeError(response, upstream.StatusCode, "structured provider request failed")
		return
	}
	responseBody, ok := readBounded(upstream.Body, s.config.Server.MaxResponseBytes)
	if !ok {
		s.writeError(response, http.StatusBadGateway, "upstream response exceeded configured limit")
		return
	}
	result, tokenUsage, err := structuredChatResult(responseBody, envelope.Schema)
	if err != nil {
		s.providerErrors.Add(1)
		s.writeError(response, http.StatusBadGateway, "provider returned invalid structured decision output")
		return
	}
	resultBody, err := json.Marshal(contract.StructuredDecisionResponse{
		Mode: "structured", Provider: client.ProviderName(), Model: envelope.Model,
		Result: result, Usage: tokenUsage,
	})
	if err != nil {
		s.writeError(response, http.StatusInternalServerError, "could not encode structured decision result")
		return
	}
	s.reportUsage(request, client.ProviderName(), envelope.Model, usage.ParseJSON(responseBody), upstreamDuration, upstream.Attempts, false)
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(http.StatusOK)
	_, _ = response.Write(resultBody)
}

func structuredChatRequest(request contract.StructuredDecisionRequest) ([]byte, error) {
	format := map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name": "decision_result", "strict": true, "schema": request.Schema,
		},
	}
	messages := []map[string]string{{"role": "user", "content": string(request.Input)}}
	body, err := json.Marshal(map[string]any{
		"model": request.Model, "messages": messages, "response_format": format,
	})
	if err != nil {
		return nil, err
	}
	return body, nil
}

func structuredChatResult(data, schema []byte) (json.RawMessage, json.RawMessage, error) {
	var response struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(data, &response); err != nil || len(response.Choices) == 0 {
		return nil, nil, errors.New("provider response has no chat choice")
	}
	content := response.Choices[0].Message.Content
	var output []byte
	if err := json.Unmarshal(content, &output); err != nil {
		var text string
		if err := json.Unmarshal(content, &text); err != nil {
			return nil, nil, errors.New("provider content is not a JSON string")
		}
		output = []byte(text)
	}
	result, err := contract.ValidateStructuredOutput(schema, output)
	if err != nil {
		return nil, nil, err
	}
	if len(response.Usage) > 0 && !json.Valid(response.Usage) {
		return nil, nil, errors.New("provider usage is invalid")
	}
	return result, response.Usage, nil
}

func (s *Server) recordRouteMetric(providerName, model string, status, attempts int) {
	s.routeMu.Lock()
	key := routeKey{provider: boundedMetricLabel(providerName), model: boundedMetricLabel(model)}
	metric := s.routeStats[key]
	if metric == nil {
		metric = &routeMetric{statuses: make(map[int]*atomic.Uint64)}
		s.routeStats[key] = metric
	}
	statusMetric := metric.statuses[status]
	if statusMetric == nil {
		statusMetric = &atomic.Uint64{}
		metric.statuses[status] = statusMetric
	}
	s.routeMu.Unlock()
	metric.requests.Add(1)
	statusMetric.Add(1)
	if status >= http.StatusBadRequest {
		metric.errors.Add(1)
	}
	metric.retries.Add(retryCount(attempts))
}

func (s *Server) recordRetryReason(reason string) {
	reason = boundedMetricLabel(reason)
	s.routeMu.Lock()
	metric := s.retryReasons[reason]
	if metric == nil {
		metric = &atomic.Uint64{}
		s.retryReasons[reason] = metric
	}
	s.routeMu.Unlock()
	metric.Add(1)
}

func (s *Server) copyUpstreamError(response http.ResponseWriter, upstream provider.Response) {
	body, ok := readBounded(upstream.Body, s.config.Server.MaxResponseBytes)
	if !ok {
		s.writeError(response, http.StatusBadGateway, "upstream error response exceeded configured limit")
		return
	}
	copyHeaders(response.Header(), upstream.Header)
	response.WriteHeader(upstream.StatusCode)
	_, _ = response.Write(body)
}

func (s *Server) streamResponse(response http.ResponseWriter, upstream provider.Response) (bool, time.Duration) {
	completed, firstByte, _ := s.streamResponseWithUsage(response, upstream)
	return completed, firstByte
}

func (s *Server) streamResponseWithUsage(response http.ResponseWriter, upstream provider.Response) (bool, time.Duration, usage.Tokens) {
	copyHeaders(response.Header(), upstream.Header)
	if response.Header().Get("Content-Type") == "" {
		response.Header().Set("Content-Type", "text/event-stream")
	}
	response.Header().Set("Cache-Control", "no-cache, no-transform")
	response.Header().Set("Connection", "keep-alive")
	response.Header().Set("X-Accel-Buffering", "no")
	response.WriteHeader(upstream.StatusCode)
	flusher, canFlush := response.(http.Flusher)
	if canFlush {
		flusher.Flush()
	}
	// Most SSE events are small; cap the per-stream read buffer rather than
	// allocating 32 KiB for the lifetime of every concurrent stream.
	buffer := make([]byte, 4*1024)
	started := time.Now()
	var firstByte time.Duration
	var streamUsage usage.Tokens
	var usageTail string
	var streamTail [len(doneMarker) - 1]byte
	tailLength := 0
	done := false
	watchdog := newStreamWatchdog(upstream.Body, s.config.Server.StreamIdleTimeout)
	defer watchdog.Stop()
	for {
		count, err := upstream.Body.Read(buffer)
		if watchdog.Expired() {
			err = context.DeadlineExceeded
		}
		if count > 0 {
			if firstByte == 0 {
				firstByte = time.Since(started)
			}
			if _, writeErr := response.Write(buffer[:count]); writeErr != nil {
				return false, firstByte, streamUsage
			}
			usageTail += string(buffer[:count])
			if separator := strings.LastIndex(usageTail, "\n\n"); separator >= 0 {
				if parsed := usage.ParseSSE([]byte(usageTail[:separator+2])); parsed.Total > 0 {
					streamUsage = parsed
				}
				usageTail = usageTail[separator+2:]
			}
			if streamContainsDone(&streamTail, &tailLength, buffer[:count]) {
				done = true
			}
			watchdog.Reset()
			if canFlush {
				flusher.Flush()
			}
		}
		if err != nil {
			return done && errors.Is(err, io.EOF), firstByte, streamUsage
		}
	}
}

const doneMarker = "data: [DONE]"

func streamContainsDone(tail *[len(doneMarker) - 1]byte, tailLength *int, chunk []byte) bool {
	if bytes.Contains(chunk, []byte(doneMarker)) {
		updateStreamTail(tail, tailLength, chunk)
		return true
	}
	// Only the previous marker-length suffix and the current marker-length
	// prefix can form a marker across a read boundary. Keeping this bounded
	// avoids allocations while correctly handling any split point.
	var combined [2*len(doneMarker) - 1]byte
	combinedLength := copy(combined[:], tail[:*tailLength])
	combinedLength += copy(combined[combinedLength:], chunk)
	if bytes.Contains(combined[:combinedLength], []byte(doneMarker)) {
		updateStreamTail(tail, tailLength, chunk)
		return true
	}
	updateStreamTail(tail, tailLength, chunk)
	return false
}

func updateStreamTail(tail *[len(doneMarker) - 1]byte, tailLength *int, chunk []byte) {
	keep := len(doneMarker) - 1
	if len(chunk) >= keep {
		copy(tail[:], chunk[len(chunk)-keep:])
		*tailLength = keep
		return
	}
	if *tailLength+len(chunk) > keep {
		shift := *tailLength + len(chunk) - keep
		copy(tail[:], tail[shift:*tailLength])
		*tailLength -= shift
	}
	copy(tail[*tailLength:], chunk)
	*tailLength += len(chunk)
}

func (s *Server) recordDuration(target *atomic.Uint64, duration time.Duration) {
	if milliseconds := duration.Milliseconds(); milliseconds > 0 {
		target.Add(uint64(milliseconds)) // #nosec G115 -- duration is non-negative and bounded by process lifetime.
	}
}

type streamWatchdog struct {
	reader  io.ReadCloser
	reset   chan struct{}
	stop    chan struct{}
	expired atomic.Bool
	done    chan struct{}
}

func newStreamWatchdog(reader io.ReadCloser, timeout time.Duration) *streamWatchdog {
	watchdog := &streamWatchdog{reader: reader, reset: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	if timeout <= 0 {
		close(watchdog.done)
		return watchdog
	}
	go func() {
		defer close(watchdog.done)
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		for {
			select {
			case <-watchdog.reset:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(timeout)
			case <-timer.C:
				watchdog.expired.Store(true)
				_ = reader.Close()
				return
			case <-watchdog.stop:
				return
			}
		}
	}()
	return watchdog
}

func (w *streamWatchdog) Reset() {
	select {
	case w.reset <- struct{}{}:
	default:
	}
}

func (w *streamWatchdog) Expired() bool { return w.expired.Load() }

func (w *streamWatchdog) Stop() {
	select {
	case <-w.done:
		return
	default:
	}
	select {
	case <-w.stop:
	default:
		close(w.stop)
	}
	<-w.done
}

func readBounded(reader io.Reader, limit int64) ([]byte, bool) {
	if limit <= 0 {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false
	}
	return data, true
}

func validateEmbeddingResponse(requestBody, responseBody []byte) error {
	_, err := normalizeEmbeddingResponse(requestBody, responseBody)
	return err
}

func normalizeEmbeddingResponse(requestBody, responseBody []byte) ([]byte, error) {
	request, err := contract.DecodeEmbeddingRequest(requestBody)
	if err != nil {
		return nil, err
	}
	expected, err := request.InputCount()
	if err != nil {
		return nil, err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return nil, fmt.Errorf("provider returned invalid embedding JSON: %w", err)
	}
	data, ok := envelope["data"]
	if !ok {
		return nil, errors.New("provider embedding response is missing data")
	}
	var response []contract.EmbeddingData
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("provider returned invalid embedding data: %w", err)
	}
	if len(response) != expected {
		return nil, fmt.Errorf("provider returned %d embeddings for %d inputs", len(response), expected)
	}
	dimension := 0
	needsNormalization := false
	seen := make(map[int]struct{}, len(response))
	for _, item := range response {
		if item.Index < 0 || item.Index >= expected {
			return nil, fmt.Errorf("provider returned invalid embedding index %d", item.Index)
		}
		if _, ok := seen[item.Index]; ok {
			return nil, fmt.Errorf("provider returned duplicate embedding index %d", item.Index)
		}
		seen[item.Index] = struct{}{}
		if item.Index != len(seen)-1 {
			needsNormalization = true
		}
		if len(item.Embedding) == 0 {
			return nil, fmt.Errorf("provider returned an empty embedding at index %d", item.Index)
		}
		if dimension == 0 {
			dimension = len(item.Embedding)
		} else if len(item.Embedding) != dimension {
			return nil, errors.New("provider returned embeddings with inconsistent dimensions")
		}
		for _, value := range item.Embedding {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return nil, fmt.Errorf("provider returned a non-finite embedding value at index %d", item.Index)
			}
		}
	}
	if !needsNormalization {
		return responseBody, nil
	}
	sort.Slice(response, func(left, right int) bool { return response[left].Index < response[right].Index })
	ordered, err := json.Marshal(response)
	if err != nil {
		return nil, fmt.Errorf("marshal normalized embeddings: %w", err)
	}
	envelope["data"] = ordered
	normalized, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("marshal normalized embedding response: %w", err)
	}
	return normalized, nil
}

func (s *Server) clientsFor(model string) ([]provider.ClientAPI, error) {
	return s.clientsForCapability(model, "", true)
}

func (s *Server) clientsForCapability(model, capability string, allowFallback bool) ([]provider.ClientAPI, error) {
	providerName, ok := s.routes.ProviderFor(model)
	if !ok {
		return nil, fmt.Errorf("no provider route configured for model %q", model)
	}
	providerNames := []string{providerName}
	if allowFallback {
		for _, route := range s.config.ModelList {
			if route.ModelName == model {
				providerNames = append(providerNames, route.Fallbacks...)
				break
			}
		}
	}
	clients := make([]provider.ClientAPI, 0, len(providerNames))
	var primary provider.ClientAPI
	for _, name := range providerNames {
		client, exists := s.providers[name]
		if !exists {
			continue
		}
		if capability != "" {
			providerConfig, configured := s.config.Providers[name]
			if !configured || !config.Supports(providerConfig.Capabilities, capability) {
				continue
			}
		}
		if primary == nil {
			primary = client
		}
		if !s.providerAvailable(name) {
			continue
		}
		clients = append(clients, client)
	}
	if len(clients) == 0 {
		if primary == nil {
			if capability == "" {
				return nil, fmt.Errorf("no provider route configured for model %q", model)
			}
			return nil, fmt.Errorf("no provider route for model %q supports %s", model, capability)
		}
		// A cooldown must not make the request impossible when there is no
		// alternate route; the upstream error remains visible to the caller.
		clients = append(clients, primary)
	}
	return clients, nil
}

func (s *Server) clientFor(model string) (provider.ClientAPI, error) {
	clients, err := s.clientsFor(model)
	if err != nil {
		return nil, err
	}
	return clients[0], nil
}

func (s *Server) systemOneClientFor(model string) (provider.SystemOneClientAPI, error) {
	providerName, ok := s.routes.ProviderFor(model)
	if !ok {
		return nil, fmt.Errorf("no provider route configured for model %q", model)
	}
	providerConfig, ok := s.config.Providers[providerName]
	if !ok || !config.Supports(providerConfig.Capabilities, "systemone") {
		return nil, fmt.Errorf("provider route for model %q does not support systemOne", model)
	}
	client, ok := s.providers[providerName]
	if !ok {
		return nil, fmt.Errorf("no provider route configured for model %q", model)
	}
	typedClient, ok := client.(provider.SystemOneClientAPI)
	if !ok {
		return nil, fmt.Errorf("provider route for model %q does not support systemOne", model)
	}
	return typedClient, nil
}

func retryableUpstreamStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

func (s *Server) providerAvailable(name string) bool {
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	until := s.providerCooldown[name]
	return until.IsZero() || time.Now().After(until)
}

func (s *Server) markProviderFailure(name string) {
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	s.providerFailures[name]++
	if s.providerFailures[name] >= 2 {
		s.providerCooldown[name] = time.Now().Add(5 * time.Second)
		s.providerFailures[name] = 0
	}
}

func (s *Server) markProviderSuccess(name string) {
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	delete(s.providerFailures, name)
	delete(s.providerCooldown, name)
}

func (s *Server) reportUsage(
	request *http.Request,
	providerName string,
	model string,
	tokens usage.Tokens,
	duration time.Duration,
	attempts int,
	fallbackUsed bool,
) {
	inputCost, outputCost := s.modelCost(model)
	cost := float64(tokens.Input)*inputCost/1_000_000 + float64(tokens.Output)*outputCost/1_000_000
	event := usage.Event{
		RequestID:     request.Header.Get("X-Request-ID"),
		UserID:        request.Header.Get("X-Thingd-User-Id"),
		ProjectID:     request.Header.Get("X-Thingd-Project-Id"),
		InstanceID:    request.Header.Get("X-Thingd-Instance-Id"),
		Operation:     request.Header.Get("X-Thingd-Operation"),
		Gateway:       "go-feather-route",
		Provider:      providerName,
		Model:         model,
		InputTokens:   tokens.Input,
		OutputTokens:  tokens.Output,
		TotalTokens:   tokens.Total,
		EstimatedCost: cost,
		Status:        "completed",
		DurationMs:    duration.Milliseconds(),
		AttemptCount:  attempts,
		FallbackUsed:  fallbackUsed,
	}
	go s.usageReporter.Report(event)
}

func (s *Server) modelCost(model string) (float64, float64) {
	for _, route := range s.config.ModelList {
		if route.ModelName == model {
			return route.InputCost, route.OutputCost
		}
	}
	return 0, 0
}

func (s *Server) authorized(request *http.Request) bool {
	if s.config.Auth.APIKey == "" {
		return true
	}
	expected := []byte("Bearer " + s.config.Auth.APIKey)
	actual := []byte(request.Header.Get("Authorization"))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func (s *Server) writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}

func (s *Server) writeError(response http.ResponseWriter, status int, message string) {
	s.writeJSON(response, status, map[string]any{"error": map[string]string{"message": message, "type": "go_feather_route_error"}})
}

func copyHeaders(destination, source http.Header) {
	for _, name := range []string{"Content-Type", "Retry-After", "X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset"} {
		if value := source.Get(name); value != "" {
			destination.Set(name, value)
		}
	}
}

type metricsResponseWriter struct {
	http.ResponseWriter
	statusCode int
	bytes      int64
}

func (w *metricsResponseWriter) WriteHeader(statusCode int) {
	if w.statusCode != 0 {
		return
	}
	w.statusCode = statusCode
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *metricsResponseWriter) Write(data []byte) (int, error) {
	if w.statusCode == 0 {
		w.WriteHeader(http.StatusOK)
	}
	count, err := w.ResponseWriter.Write(data)
	w.bytes += int64(count)
	return count, err
}

func (w *metricsResponseWriter) Flush() {
	if w.statusCode == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func requestID(candidate string) string {
	if isSafeRequestID(candidate) {
		return candidate
	}
	var value [16]byte
	if _, err := rand.Read(value[:]); err == nil {
		return hex.EncodeToString(value[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 10)
}

func retryCount(attempts int) uint64 {
	if attempts <= 1 {
		return 0
	}
	return uint64(attempts - 1) // #nosec G115 -- attempts is checked above and bounded by the provider retry policy.
}

func isSafeRequestID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if character < 0x21 || character > 0x7e {
			return false
		}
	}
	return true
}
