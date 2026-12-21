# Routing

Model aliases and provider rules map client-facing model names to configured
provider names. They are loaded from YAML, so adding a provider or model does
not require a Go code change.

The gateway matches the requested model against configuration, selects a
provider client, forwards the request to its base URL, and returns the JSON or
SSE response to the caller.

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
