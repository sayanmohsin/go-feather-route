---
layout: home
title: Go Feather Route — a small model gateway in Go
description: Route supported chat and embeddings requests through a small, self-hosted OpenAI-compatible gateway.

hero:
  name: Go Feather Route
  text: Route models. Keep the footprint small.
  tagline: One self-hosted endpoint for supported chat, embeddings, and streaming requests. Keep provider credentials on the server and route models through configuration.
  actions:
    - theme: brand
      text: Start routing →
      link: /getting-started
    - theme: alt
      text: View on GitHub
      link: https://github.com/sayanmohsin/go-feather-route
    - theme: alt
      text: Docker Hub
      link: https://hub.docker.com/r/sayanmohsin/go-feather-route
    - theme: alt
      text: Benchmark details
      link: /benchmarks

features:
  - icon: ⚡
    title: One small service
    details: Run a static Go binary without a database, queue, or dashboard.
  - icon: ◌
    title: Bounded work
    details: Set request limits, timeouts, and separate concurrency caps for chat, embeddings, and streams.
  - icon: ≋
    title: Stream responses
    details: Forward server-sent events and cancel upstream work when clients disconnect.
  - icon: ⇄
    title: Supported API surface
    details: Route Chat Completions and embeddings with model discovery; other OpenAI APIs are not implied.
---

<div class="benchmark-note">
  <strong>Compatibility:</strong> the current surface covers chat completions,
  embeddings, model discovery, and server-sent events. Provider behavior still
  varies; review the <a href="https://sayanmohsin.github.io/go-feather-route/litellm-compatibility">compatibility contract</a>
  and <a href="https://sayanmohsin.github.io/go-feather-route/compatibility-gaps">known gaps</a> before switching an integration.
</div>

The gateway also has an opt-in typed `POST /v1/systemone` extension for bounded
choice, noul, and score decisions. It is a separate contract, not part of the
OpenAI-compatible surface; see the [typed provider guide](providers.md#typed-systemone-providers).

## How a request moves

```mermaid
flowchart LR
    client[OpenAI-compatible client] --> auth[Bearer authentication]
    auth --> limits[Body, timeout, and concurrency limits]
    limits --> route[Model alias routing]
    route --> upstream[OpenAI-compatible provider]
    upstream --> response[JSON or streamed SSE response]
    response --> client
```

## Choose your next step

<div class="path-grid">
  <a class="path-card" href="https://sayanmohsin.github.io/go-feather-route/getting-started"><h3>Run it locally</h3><p>Start the gateway with one provider key, then verify health and model access.</p></a>
  <a class="path-card" href="https://sayanmohsin.github.io/go-feather-route/docker"><h3>Deploy with Docker</h3><p>Run the non-root image and inject provider credentials when the container starts.</p></a>
  <a class="path-card" href="https://sayanmohsin.github.io/go-feather-route/configuration"><h3>Configure model routes</h3><p>Map client-facing model names to provider models and set fallback behavior.</p></a>
  <a class="path-card" href="https://sayanmohsin.github.io/go-feather-route/authentication"><h3>Protect the endpoint</h3><p>Set the gateway bearer token and review the authentication boundary.</p></a>
  <a class="path-card" href="https://sayanmohsin.github.io/go-feather-route/benchmarks"><h3>Review benchmark evidence</h3><p>See the exact workload and platform limits behind the reference measurements.</p></a>
  <a class="path-card" href="https://sayanmohsin.github.io/go-feather-route/troubleshooting"><h3>Troubleshoot a run</h3><p>Check common configuration, connection, readiness, and provider errors.</p></a>
</div>

<div class="benchmark-note">
  <strong>Performance evidence:</strong> reference measurements are workload- and
  platform-specific, not production guarantees. Read the
  <a href="https://sayanmohsin.github.io/go-feather-route/benchmarks">benchmark methodology and results</a> before using them
  to size a deployment.
</div>

## Long-term direction

The project is designed to remain a small operational boundary as its
capabilities grow: more compatible providers, multimodal requests, per-tenant
quotas, usage metrics, health-aware routing, graceful degradation, memory-aware
deployment profiles, and a planned Thingd MCP data boundary.

```mermaid
flowchart TB
    gateway[Go Feather Route]
    gateway --> chat[Chat and streaming]
    gateway --> models[Model discovery and aliases]
    gateway --> ops[Health, readiness, and metrics]
    gateway --> embeddings[Embeddings]
    gateway -. opt-in .-> systemone[Typed systemOne decisions]
    gateway -. planned, separate .-> thingd[Thingd MCP data capabilities]
```

## Start with Docker

<pre class="terminal-panel"><code>docker run --rm -p 4000:4000 \
  -e GOFEATHERROUTE_API_KEY=gateway-key \
  -e OPENAI_API_KEY=your-key \
  sayanmohsin/go-feather-route:0.1.0</code></pre>

The router owns authentication, limits, provider selection, streaming, and
operational boundaries. Provider credentials are injected at runtime. Read the
  [security model](https://sayanmohsin.github.io/go-feather-route/security),
  [API reference](https://sayanmohsin.github.io/go-feather-route/api), and
  [deployment guide](https://sayanmohsin.github.io/go-feather-route/deployment)
  before placing it behind a public endpoint.
