# Go Feather Route JavaScript SDK

HTTP client for a self-hosted Go Feather Route gateway. Provider credentials
stay in the gateway; this package uses the gateway URL and bearer key.

```js
import { Client } from "@sayanmohsin/go-feather-route";

const client = new Client({
  baseURL: process.env.GOFEATHERROUTE_URL,
  apiKey: process.env.GOFEATHERROUTE_API_KEY,
});

const result = await client.chat({
  model: "gpt-4o-mini",
  messages: [{ role: "user", content: "Say hello." }],
});
```

Supports chat, async iterable SSE streaming, embeddings, and native System One
decisions. Requests accept `AbortSignal`; errors expose HTTP status and request
ID. Structured chat decisions and embedded Node.js mode are not included.
See the project documentation for complete examples.
