# LiteLLM compatibility gap matrix

This matrix tracks standalone Go Feather Route parity with the LiteLLM
behavior identified for Thingd Cloud. It is an engineering and migration
checklist, not evidence of the currently deployed gateway. Cloud deployment
status and any migration decision must be verified separately.

| Area | Status | Evidence or remaining work | Priority |
| --- | --- | --- | --- |
| Chat endpoint and OpenAI request shape | Supported | Router forwards the bounded request body to `/v1/chat/completions` | P0 |
| JSON-object responses | Partial | `response_format` is forwarded; add Cloud-shaped fixture assertions for Ollama | P0 |
| Model aliases and provider routing | Supported | Configuration routes aliases and translates Ollama aliases to upstream model names | P0 |
| Gateway authentication | Supported | Protected API endpoints require the gateway bearer key | P0 |
| Provider authentication | Supported | Provider keys are injected at runtime and sent upstream | P0 |
| Non-streaming usage passthrough | Supported | Upstream response and headers are copied within response limits | P0 |
| Streaming SSE forwarding | Partial | Forwarding and termination exist; verify Cloud stream parsing and final usage with Ollama | P0 |
| Client cancellation | Partial | Request context is propagated; add provider-observed cancellation fixture | P0 |
| Bounded retries and ordered fallbacks | Supported | Retryable HTTP responses advance through configured providers; ambiguous transport failures are not replayed | P0 |
| Timeout behavior | Supported | Request context uses the configured upstream timeout | P1 |
| Embedding endpoint | Supported | Single and batch forwarding plus response validation tests exist; Ollama alias mapping is covered | P0 |
| Native System One decisions | Supported | Explicit `/v1/systemone` contract, typed response validation, bounded concurrency, and provider capability checks are covered by router tests | P0 |
| Structured JSON Schema decisions | Partial | Explicit `/v1/decisions` mode and output validation are implemented; provider-specific schema support and broad schema fixtures still need qualification | P0 |
| Embedding worker payloads | Not verified | Replay the Cloud worker-shaped batch and failure cases | P0 |
| Project memory workloads | Not verified | Validate indexing, retrieval, dimensions, and rebuild behavior through the gateway | P0 |
| OpenAI-compatible errors | Partial | Error forwarding exists; compare exact Cloud error parsing and status expectations | P1 |
| Request ID propagation | Supported | Gateway request ID is forwarded as `X-Request-ID` | P1 |
| Usage and reservation accounting | Partial | Optional normalized usage events are delivered best-effort; consumer deduplication, quotas, and settlement require separate verification | P0 |
| Cloud caching and quotas | Cloud-owned | Must remain outside the gateway and be tested during a future integration phase | P0 |
| Health and readiness | Supported | Liveness, readiness, status, model status, and metrics endpoints exist | P1 |
| Low-memory operation | Not qualified | Repeat representative workloads with immutable images and recorded cgroup data; existing microbenchmarks do not establish a container resource envelope | P1 |

## Priority meaning

- **P0** — required before any Cloud integration review.
- **P1** — required before a compatibility-focused release.

The matrix should be updated only when source, tests, or reproducible benchmark
evidence changes the status. It must not be used to enable Go Feather Route in
Thingd Cloud.
