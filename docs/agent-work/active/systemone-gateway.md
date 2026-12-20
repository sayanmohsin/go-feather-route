# Typed systemOne gateway route

Status: Implemented as an opt-in Go Feather capability; live provider
qualification remains pending.

## Scope

Go Feather exposes authenticated `POST /v1/systemone` for typed decision
providers. The route is provider-neutral, non-streaming, bounded, and separate
from chat and embeddings. Consumers retain policy, quotas, reservations,
sanitization, fallback, and review ownership.

## Boundary

- Go Feather owns provider credentials, upstream request transport, model
  routing, request limits, timeout/cancellation handling, typed response
  validation, usage forwarding, and provider metrics.
- A provider must explicitly opt into `systemone`; existing providers and
  default configuration remain unchanged.
- Typed requests make exactly one upstream attempt and never use configured
  model fallbacks. Consumers handle provider failure and manual review.
- Logs and gateway errors do not include typed request or provider response
  bodies.
- The typed request deadline includes admission queueing. Numeric answer
  values must be present and non-null.

## Integration

Clients send the gateway bearer key to `/v1/systemone` and may include an
`X-Request-ID` correlation header. Go Feather keeps the provider key
server-side. Qualification should use pinned models and sanitized fixtures.

## Validation

The route has contract, provider, router, configuration, usage, cancellation,
no-fallback, and documentation coverage. Run the repository checks from
`AGENTS.md`; live provider accuracy, leakage, latency, failure, and accounting
remain unverified.

Review fixes add tests for queued timeouts, null numeric values, and redaction
of malformed provider answers. `make check`, `make race`, `make bench`, Nice
Code, Markdown lint, the documentation link checker, and the local container
health check passed on Go 1.27.5. These checks do not establish provider
compatibility or performance improvements. The M0 contract and benchmark
baseline remains open; revert the typed route changes together if needed.
