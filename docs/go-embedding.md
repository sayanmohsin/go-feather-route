# Use Go Feather Route in a Go application

The root `feather` package supports direct in-process chat, streaming,
embeddings, native System One decisions, and explicit structured decisions. It
also exposes the HTTP handler when an application needs to mount the gateway on its own mux. Both paths use
the same router, provider configuration, concurrency limits, timeout policy,
and usage reporting. The host application owns any listener, TLS, and shutdown.

```go
package main

import (
  "log"
  "net/http"

  feather "github.com/sayanmohsin/go-feather-route"
)

func main() {
  gateway, err := feather.New(feather.Options{ConfigPath: "config/defaults.yaml"})
  if err != nil {
    log.Fatal(err)
  }
  mux := http.NewServeMux()
  mux.Handle("/", gateway.Handler())
  log.Fatal(http.ListenAndServeTLS(":8443", "server.crt", "server.key", mux))
}
```

Embedding the package does not start another listener, so it adds no gateway
TLS endpoint or network hop. The host application still needs network access
and TLS to reach remote providers. Mounting `Handler()` lets the host choose
its listener, TLS certificates, routing, and shutdown policy.

## Direct Go calls

The request types expose common fields and an `Extra` map for valid JSON
provider fields not represented directly. Responses include the HTTP status,
headers, and raw JSON body so provider extension fields remain available.

```go
func ask(ctx context.Context, gateway *feather.Gateway) error {
  response, err := gateway.Chat(ctx, feather.ChatRequest{
    Model:    "gpt-4o-mini",
    Messages: json.RawMessage(`[{"role":"user","content":"Hello"}]`),
    Extra: map[string]json.RawMessage{
      "temperature": json.RawMessage(`0.2`),
    },
  })
  if err != nil {
    return err
  }
  var result feather.ChatCompletionResponse
  if err := response.Decode(&result); err != nil {
    return err
  }
  fmt.Println(result.Choices[0].Message.Content)
  return nil
}
```

Use `gateway.Embeddings(ctx, feather.EmbeddingRequest{...})` for embeddings,
`gateway.SystemOne(ctx, feather.SystemOneRequest{...})` for native typed
decisions, and `gateway.StructuredDecision(ctx, feather.StructuredDecisionRequest{...})`
for a JSON-Schema decision from a compatible chat provider. The latter requires
`Mode: "structured"`. All operations honor the supplied context. `Response.Decode`
returns a typed `*feather.APIError` on non-success status; use `errors.As` to
inspect its HTTP status and stable error type. Raw response headers and body are
also available for provider extension fields.

```go
func embed(ctx context.Context, gateway *feather.Gateway) error {
  response, err := gateway.Embeddings(ctx, feather.EmbeddingRequest{
    Model: "text-embedding-3-small",
    Input: json.RawMessage(`"A small example"`),
  })
  if err != nil {
    return err
  }
  var result feather.EmbeddingResponse
  if err := response.Decode(&result); err != nil {
    return err
  }
  fmt.Printf("received %d vectors\n", len(result.Data))
  return nil
}
```

For typed decisions, choose one mode explicitly. The structured mode validates
chat output against the supplied JSON Schema:

```go
func decide(ctx context.Context, gateway *feather.Gateway) error {
  response, err := gateway.StructuredDecision(ctx, feather.StructuredDecisionRequest{
    Mode:   "structured",
    Model:  "gpt-4o-mini",
    Input:  json.RawMessage(`{"text":"Allow access?"}`),
    Schema: json.RawMessage(`{"type":"object","properties":{"allow":{"type":"boolean"}},"required":["allow"],"additionalProperties":false}`),
  })
  if err != nil {
    return err
  }
  var result feather.StructuredDecisionResponse
  if err := response.Decode(&result); err != nil {
    return err
  }
  fmt.Printf("mode=%s provider=%s result=%s\n", result.Mode, result.Provider, result.Result)
  return nil
}
```

Native System One uses a different request contract and requires a provider
with its native capability. Neither mode silently changes to the other, and
chat-model confidence is not a calibrated probability.

```go
func classify(ctx context.Context, gateway *feather.Gateway) error {
  response, err := gateway.SystemOne(ctx, feather.SystemOneRequest{
    Model: "jev-latest",
    State: json.RawMessage(`{"text":"Example content"}`),
    Questions: map[string]feather.SystemOneQuestion{
      "sensitive": {
        Type:         "noul",
        Instructions: json.RawMessage(`"Is this sensitive?"`),
      },
    },
  })
  if err != nil {
    return err
  }
  var result feather.SystemOneResponse
  if err := response.Decode(&result); err != nil {
    return err
  }
  fmt.Printf("received %d answers\n", len(result.Answers))
  return nil
}
```

## Streaming

`gateway.Stream` sets `stream: true` and returns once response headers arrive.
Read the body incrementally and close the stream on completion or cancellation.
Closing it cancels upstream work and releases the configured concurrency slot.

```go
func stream(ctx context.Context, gateway *feather.Gateway, output io.Writer) error {
  stream, err := gateway.Stream(ctx, feather.ChatRequest{
    Model:    "gpt-4o-mini",
    Messages: json.RawMessage(`[{"role":"user","content":"Tell me a short story."}]`),
  })
  if err != nil {
    return err
  }
  defer func() { _ = stream.Close() }()
  if stream.StatusCode >= http.StatusBadRequest {
    return fmt.Errorf("stream request failed with HTTP %d", stream.StatusCode)
  }
  _, err = io.Copy(output, stream.Body)
  return err
}
```

The streaming body is a backpressured reader. A slow reader slows forwarding;
closing the body cancels the request.

Provider and gateway credentials remain in the host process environment or
secret manager. Direct methods use the gateway key configured by `New`; mounted
HTTP routes still require callers to send that key as a bearer token.

The call examples use `context.Context`, `encoding/json`, `fmt`, `io`, and
the root package import shown above. Applications should wrap
each provider call in a deadline appropriate to their own request lifecycle.
