# API reference

Go Feather Route exposes a small OpenAI-compatible surface plus operational
endpoints. The complete machine-readable contract is in
[`openapi.yaml`](openapi.yaml).

## Request flow

1. The client sends a request to the gateway.
2. The gateway authenticates it, applies limits, and selects a provider.
3. The provider returns JSON or an SSE stream.
4. The gateway forwards the compatible response and records bounded usage data.

## Authentication

Set `Authorization: Bearer <GOFEATHERROUTE_API_KEY>` for protected routes:

- `GET /v1/models`
- `POST /v1/chat/completions`
- `POST /v1/embeddings`
- `POST /v1/systemone`
- `POST /v1/decisions`
- `GET /status/models`
- `GET /status/models/{model}`

Liveness, readiness, aggregate status, metrics, and the container healthcheck
path are unauthenticated so infrastructure can probe them.

## Endpoints

### Health and operations

- `GET /health/live` and `/health/liveliness` return `{ "object": "health", "status": "ok" }`.
- `GET /ready` returns `200` when at least one configured route has provider credentials, otherwise `503`.
- `GET /status` returns gateway counters and configured model count.
- `GET /status/models` lists aliases; `/status/models/{model}` returns route and credential status.
- `GET /metrics` returns Prometheus-compatible counters.

Gateway responses include `Server: Go-Feather-Route` and a generated or
preserved `X-Request-ID`. Provider rate-limit headers are forwarded from a
small allowlist; hop-by-hop and authorization headers are never returned.

### `GET /v1/models`

Returns configured `model_list` aliases in OpenAI list format. Provider-
qualified models enabled only by `route_rules` are routable but are not
enumerated unless they also have a `model_list` entry.

### `POST /v1/embeddings`

Accepts an OpenAI-compatible embedding request. `model` and `input` are
required; `input` may be a string or an array of strings. The request is
forwarded to the selected provider. Responses are size-limited and vectors are
validated and ordered by index. When ordering is required, top-level response
fields are retained, but additional fields on individual vector entries are
not preserved. Provider usage metadata is retained.

```bash
curl http://127.0.0.1:4000/v1/embeddings \
  -H 'Authorization: Bearer gateway-key' \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "text-embedding-3-small",
    "input": ["first record", "second record"]
  }'
```

### `POST /v1/chat/completions`

Accepts an OpenAI-compatible chat request. `model` is required. The body is
forwarded to the selected provider after gateway limits and routing are
applied. Use `stream: true` for Server-Sent Events forwarding.

```bash
curl http://127.0.0.1:4000/v1/chat/completions \
  -H 'Authorization: Bearer gateway-key' \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "gpt-4o-mini",
    "messages": [{"role": "user", "content": "Hello"}]
  }'
```

### `POST /v1/systemone`

Accepts a validated typed decision request with `model`, JSON-compatible
`state`, and named `questions`. Supported question types are `choice`, `noul`,
and `score`; the response contains matching typed answers and
`usage.input_tokens`/`usage.output_tokens`. The route is authenticated,
non-streaming, bounded by `server.max_concurrent_systemone`, and requires an
explicit `systemone` provider capability.
The request timeout includes time waiting for a typed-decision slot; a request
that expires in the queue returns `408`. Invalid provider answers return a
generic `502` without exposing the provider response.

```bash
curl http://127.0.0.1:4000/v1/systemone \
  -H 'Authorization: Bearer gateway-key' \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "jev-latest",
    "state": {"source": "sanitized-schema"},
    "questions": {
      "sensitive": {
        "type": "noul",
        "instructions": "Is this field sensitive?"
      }
    }
  }'
```

### `POST /v1/decisions`

Accepts a chat-model decision only when the request explicitly sets
`"mode":"structured"` and the selected provider explicitly advertises the
`structured` capability. The request includes arbitrary JSON `input` and a
JSON Schema. The gateway sends the schema using the provider's structured chat
output format and validates the returned JSON before responding.

```bash
curl http://127.0.0.1:4000/v1/decisions \
  -H 'Authorization: Bearer gateway-key' \
  -H 'Content-Type: application/json' \
  -d '{
    "mode": "structured",
    "model": "gpt-4o-mini",
    "input": {"text": "Allow access?"},
    "schema": {
      "type": "object",
      "properties": {"allow": {"type": "boolean"}},
      "required": ["allow"],
      "additionalProperties": false
    }
  }'
```

The response identifies `mode`, `provider`, `model`, and the validated
`result`, with provider usage when available. Unsupported capability is a
`400`; invalid provider output is a generic `502`. This mode does not fall back
to native System One. It does not turn a chat model's confidence into a
calibrated probability. Use `/v1/systemone` for providers implementing the
native contract.

## Errors

Errors use the OpenAI-compatible shape:

```json
{"error":{"message":"invalid or missing bearer token","type":"go_feather_route_error"}}
```

The gateway uses `401` for authentication failures, `400` for invalid input,
`413` for oversized bodies, `502` for upstream failures, and `503` for
degraded readiness.

Multimodal requests and per-tenant quotas remain long-term directions. Usage
accounting, quotas, reservations, and tenant policy stay outside the gateway.
