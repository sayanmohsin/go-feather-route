# Routing

Model aliases and provider rules map client-facing model names to configured
provider names. They are loaded from YAML, so adding a provider or model does
not require a Go code change.

```mermaid
flowchart LR
    request[model: gpt-4o-mini] --> alias[Configured alias]
    alias --> provider[Provider client]
    provider --> endpoint[Provider base URL /chat/completions]
    endpoint --> result[JSON or SSE response]
```

The router first checks an exact `model_list` alias. For an unlisted model, it
can use a matching `route_rules` pattern, including the provider prefix in
`provider/model` form. Provider aliases are translated to upstream model
identifiers at the provider boundary, so clients keep stable names while
Ollama can use names such as `qwen3:4b` and `nomic-embed-text`. Provider base
URLs and credentials are loaded from the typed configuration system.

Non-streaming chat and embedding requests can retry once per provider after a
429 or 5xx response, then advance through configured fallbacks if the response
remains retryable. Ambiguous transport failures are not retried. Streaming chat
does not retry the same provider, but can use a fallback after a retryable
status before forwarding begins. Typed systemOne requests do not retry or use
fallbacks. All upstream work inherits the request context and gateway timeout.
