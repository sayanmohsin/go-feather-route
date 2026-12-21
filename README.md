# Go Feather Route

[![CI](https://github.com/sayanmohsin/go-feather-route/actions/workflows/ci.yml/badge.svg)](https://github.com/sayanmohsin/go-feather-route/actions/workflows/ci.yml)
[![Documentation](https://github.com/sayanmohsin/go-feather-route/actions/workflows/docs.yml/badge.svg)](https://sayanmohsin.github.io/go-feather-route/)
[![Docker Pulls](https://img.shields.io/docker/pulls/sayanmohsin/go-feather-route)](https://hub.docker.com/r/sayanmohsin/go-feather-route)
[![Go](https://img.shields.io/badge/go-1.27.5-00ADD8.svg)](https://go.dev/)
[![License](https://img.shields.io/badge/license-Apache--2.0-00ADD8.svg)](LICENSE)

## Route model requests from one small Go service

Go Feather Route is a self-hosted gateway for chat, streaming, embeddings, and
typed decisions. Applications use the OpenAI-compatible HTTP API. Provider
keys stay in the gateway process; model names
and provider routes stay in configuration.

Run one service on a VM, edge host, homelab, or container. The core gateway
needs no database, queue, dashboard, or separate platform runtime.

[Documentation](https://sayanmohsin.github.io/go-feather-route/) · [Quickstart](docs/getting-started.md) · [API reference](docs/api.md) · [Benchmarks](docs/benchmarks.md) · [Docker Hub](https://hub.docker.com/r/sayanmohsin/go-feather-route)

New here? Start with the [getting-started guide](docs/getting-started.md), or
use the quickstart here. Check the [compatibility contract](docs/litellm-compatibility.md)
and [known gaps](docs/compatibility-gaps.md) before moving an existing integration.

## Quickstart

Prerequisites: Go 1.27.5 and an OpenAI API key.

```bash
export GOFEATHERROUTE_API_KEY=gateway-key
export OPENAI_API_KEY=your-key
go run ./cmd/go-feather-route
```

The gateway listens on `127.0.0.1:4000`. Verify that it is ready and serving
configured models:

```bash
curl http://127.0.0.1:4000/health/liveliness
curl -H 'Authorization: Bearer gateway-key' http://127.0.0.1:4000/v1/models
```

The gateway reads process environment variables and does not load `.env` files
automatically. See [environment configuration](docs/environment.md) for all
settings and [Docker deployment](docs/docker.md) for container setup.
Go applications can call chat, streaming, embeddings, and typed decisions
directly in process, or mount the HTTP handler inside their own server. See
[using Go in an application](docs/go-embedding.md).

## What you can route

- OpenAI-compatible Chat Completions and embeddings requests and errors.
- Configurable provider base URLs and model aliases.
- Ordered configured fallbacks, retryable-status routing, and provider cooldowns.
- Non-streaming and Server-Sent Events streaming responses.
- Opt-in typed `POST /v1/systemone` decisions for bounded `choice`, `noul`,
  and `score` questions, with provider credentials kept behind the gateway.
- Explicit `POST /v1/decisions` structured chat decisions, validated against
  caller-supplied JSON Schema and returned with the selected mode and provider.
- Bounded request bodies, timeouts, retries, and concurrent work.
- Liveness, readiness, status, model status, Prometheus-style metrics, and
  opt-in private runtime diagnostics.
- Provider credentials supplied only at runtime through environment injection.
- Optional sanitized token, cost, latency, and routing usage events for Cloud.
- Static, non-root, multi-architecture Docker images.
- Planned Thingd MCP integration as a separate capability boundary, never a
  core dependency.

### Compatibility scope

Chat Completions, embeddings, model discovery, and SSE streaming cover the
gateway's current OpenAI-compatible surface. Compatibility depends on the
provider and request shape; other OpenAI APIs and complete LiteLLM parity are
not implied. Check the [compatibility contract](docs/litellm-compatibility.md)
and [known gaps](docs/compatibility-gaps.md) before migrating an integration.

| Request | Current support |
| --- | --- |
| Chat Completions | JSON responses and Server-Sent Events streaming |
| Embeddings | OpenAI-compatible request and response forwarding |
| Model discovery | Configured model names through `GET /v1/models` |
| Other OpenAI APIs | Not currently implied or advertised |

Provider-specific behavior can differ. Use the API and compatibility guides to
check the request shapes and guarantees your application depends on.

## Architecture

```mermaid
flowchart LR
    client[OpenAI-compatible client] -->|Bearer token| router[Go Feather Route]
    router -->|model alias and policy| providerA[Provider endpoint A]
    router -->|model alias and policy| providerB[Provider endpoint B]
    router -. planned, separate boundary .-> mcp[Thingd MCP connector]
```

The router does not embed Thingd and does not access databases directly. The
planned connector will use the authenticated Thingd MCP boundary when added.

Native System One and structured chat decisions are separate opt-in
capabilities. The gateway never silently switches between them. See the
[provider guide](docs/providers.md#typed-systemone-providers) and the
[decision API](docs/api.md#post-v1decisions).

## Send requests locally

After starting the gateway with the quickstart above, send a chat request:

```bash
curl http://127.0.0.1:4000/v1/chat/completions \
  -H 'Authorization: Bearer gateway-key' \
  -H 'Content-Type: application/json' \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"Say hello."}]}'
```

Try streaming:

```bash
curl -N http://127.0.0.1:4000/v1/chat/completions \
  -H 'Authorization: Bearer gateway-key' \
  -H 'Content-Type: application/json' \
  -d '{"model":"gpt-4o-mini","stream":true,"messages":[{"role":"user","content":"Tell me a short story."}]}'
```

For local stalled-stream or goroutine investigations, enable the separate
loopback-only diagnostics listener:

```bash
GOFEATHERROUTE_PPROF_ADDR=127.0.0.1:6060 go run ./cmd/go-feather-route
curl 'http://127.0.0.1:6060/debug/pprof/goroutineleak?debug=1'
```

Diagnostics are disabled by default and are not available through port 4000.
See the [health and operations guide](docs/health.md) before enabling them.

## Docker

```bash
docker run --rm -p 4000:4000 \
  -e GOFEATHERROUTE_API_KEY=gateway-key \
  -e OPENAI_API_KEY=your-key \
  sayanmohsin/go-feather-route:0.1.0
```

Use Doppler, your deployment secret manager, or an equivalent runtime injector
for production credentials. Never put real credentials in a Dockerfile,
`.env.example`, committed Compose file, or image layer.

## Configuration model

Configuration precedence is supported CLI flags (`-config`, `-addr`) → environment → YAML file → safe defaults.
Non-secret defaults belong in `config/defaults.yaml`; credentials belong in
environment variables and can be injected by Doppler or CI. See the
[environment guide](docs/environment.md) and [configuration guide](docs/configuration.md).
Model names and provider mappings belong in `model_list` and `route_rules`,
not in application code. The same OpenAI-compatible SSE contract can therefore
route DeepSeek, Ollama, OpenAI, or a future provider by configuration.

## Resource profile

The benchmark harness compares the Go gateway with a pinned LiteLLM image
against the same deterministic fake provider. It records latency, throughput,
CPU, memory, I/O, process count, cgroup peaks, and OOM state where the host
exposes those measurements. The homepage shows a concise summary; the full
[benchmark methodology and results](docs/benchmarks.md) explain platform and
architecture context before the numbers are interpreted.

A preliminary Thingd Cloud canary returned 10/10 successful chat requests
through both gateways. Its small sample and differing provider response times
do not establish a performance advantage. See the [Cloud canary results](docs/benchmarks.md#thingd-cloud-canary)
and the benchmark methodology before comparing performance.

## Long-term direction

Go Feather Route is intended to grow into a small operational boundary for
model access: more OpenAI-compatible providers, multimodal requests,
per-tenant quotas, usage metrics, health-aware routing, graceful degradation,
memory-aware deployment profiles, and a planned Thingd MCP data boundary. The
standalone router remains useful without Thingd.

## Documentation

- [Documentation site](https://sayanmohsin.github.io/go-feather-route/)
- [Getting started](docs/getting-started.md)
- [API reference](docs/api.md)
- [OpenAPI contract](docs/openapi.yaml)
- [Providers and routing](docs/providers.md)
- [Environment configuration](docs/environment.md)
- [Streaming](docs/streaming.md)
- [Health and operations](docs/health.md)
- [Docker deployment](docs/docker.md)
- [Ubuntu power-box deployment](docs/deployment-power-box.md)
- [Benchmarks](docs/benchmarks.md)
- [LiteLLM compatibility contract](docs/litellm-compatibility.md)
- [Compatibility gap matrix](docs/compatibility-gaps.md)
- [Planned Thingd MCP boundary](docs/thingd-mcp.md)
- [Contributing](CONTRIBUTING.md)
- [Security](SECURITY.md)

## Development

```bash
make tools
make check
make bench
```

See [coding standards](docs/standards.md) for the project contract.

## License

Go Feather Route is available under the [Apache License 2.0](LICENSE).
