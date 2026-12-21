---
layout: home
title: Go Feather Route
description: One self-hosted Go gateway for model chat, streaming, embeddings, and typed decisions.

hero:
  name: Go Feather Route
  text: One gateway. Many models.
  tagline: Put one authenticated, configurable boundary between your applications and model providers.
  actions:
    - theme: brand
      text: Start the gateway →
      link: /getting-started
    - theme: alt
      text: View the API
      link: /api
    - theme: alt
      text: Use from Go
      link: /go-embedding
    - theme: alt
      text: View on GitHub
      link: https://github.com/sayanmohsin/go-feather-route

features:
  - icon: ⇄
    title: One endpoint
    details: Route chat, streamed responses, and embeddings through configured model aliases.
  - icon: ◉
    title: Typed decisions
    details: Choose native System One decisions or schema-validated chat decisions explicitly.
  - icon: ⏱
    title: Bounded work
    details: Set body limits, timeouts, and separate concurrency caps for interactive and embedding requests.
  - icon: ⚙
    title: Small deployment
    details: Run a static Go service without a database, queue, or dashboard.
---

Use Go Feather Route when an application needs a single place to manage model
routes, provider credentials, and request limits. Run the OpenAI-compatible
gateway as a service or call its public Go package inside an existing Go
process.

## Choose how to connect

<div class="path-grid">
  <a class="path-card" href="./getting-started.md"><h3>Run the gateway</h3><p>Start it locally with a provider key, configure a model alias, and send your first request.</p></a>
  <a class="path-card" href="./go-embedding.md"><h3>Use it from Go</h3><p>Call chat, streaming, embeddings, and typed decisions directly, or mount the HTTP handler.</p></a>
  <a class="path-card" href="./providers.md"><h3>Configure providers</h3><p>Review provider capabilities, aliases, and routing behavior.</p></a>
  <a class="path-card" href="./docker.md"><h3>Deploy with Docker</h3><p>Run the non-root image and inject credentials at startup.</p></a>
</div>

## Request path

1. The application sends an OpenAI-compatible request with its gateway key.
2. The gateway validates and bounds the request, then resolves the model route.
3. The selected provider returns JSON or SSE; the gateway forwards the response.

## Decision behavior

Choose the decision mode in the request. `POST /v1/systemone` uses a provider's
native typed decision contract. `POST /v1/decisions` asks a chat model for
schema-constrained JSON and validates the result. Providers must explicitly
advertise each capability. The gateway never switches modes automatically and
does not treat generated confidence as calibrated probability.

## Read the evidence

Compatibility varies by provider and request shape. Check the [API reference](./api.md),
[provider guide](./providers.md), [known gaps](./compatibility-gaps.md), and
[benchmark methodology](./benchmarks.md) before relying on a capability or a
performance number. Measurements apply only to their documented workloads and
platforms.
