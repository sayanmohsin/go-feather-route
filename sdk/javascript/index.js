/** An error returned by the gateway. */
export class GatewayError extends Error {
  constructor(status, message, requestId) {
    super(message);
    this.name = 'GatewayError';
    this.status = status;
    this.requestId = requestId;
  }
}

/** Client for an existing Go Feather Route HTTP gateway. */
export class Client {
  constructor({ baseURL, apiKey, fetch: fetchImpl = globalThis.fetch }) {
    if (!baseURL || typeof fetchImpl !== 'function') {
      throw new TypeError('baseURL and fetch are required');
    }
    this.baseURL = baseURL.replace(/\/+$/, '');
    this.apiKey = apiKey;
    this.fetch = fetchImpl;
  }

  async request(path, body, options = {}) {
    const headers = { 'content-type': 'application/json' };
    if (this.apiKey) headers.authorization = `Bearer ${this.apiKey}`;
    if (options.requestId) headers['x-request-id'] = options.requestId;
    const response = await this.fetch(`${this.baseURL}${path}`, {
      method: 'POST', headers, body: JSON.stringify(body), signal: options.signal,
    });
    if (!response.ok) {
      let message = `Gateway request failed (${response.status})`;
      try {
        const payload = await response.json();
        if (typeof payload?.error?.message === 'string') message = payload.error.message;
      } catch { /* Keep the generic error when the response is not JSON. */ }
      throw new GatewayError(response.status, message, response.headers.get('x-request-id'));
    }
    return response;
  }

  async chat(request, options) {
    const response = await this.request('/v1/chat/completions', { ...request, stream: false }, options);
    return response.json();
  }

  async embeddings(request, options) {
    const response = await this.request('/v1/embeddings', request, options);
    return response.json();
  }

  async decide(request, options) {
    const response = await this.request('/v1/systemone', request, options);
    return response.json();
  }

  async *streamChat(request, options) {
    const response = await this.request('/v1/chat/completions', { ...request, stream: true }, options);
    if (!response.body) throw new Error('Gateway returned an empty stream');
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let completed = false;
    try {
      while (true) {
        const { value, done } = await reader.read();
        buffer += decoder.decode(value, { stream: !done });
        let end;
        while ((end = buffer.search(/\r?\n\r?\n/)) !== -1) {
          const frame = buffer.slice(0, end);
          const separator = buffer.slice(end).match(/^\r?\n\r?\n/)[0];
          buffer = buffer.slice(end + separator.length);
          const data = frame.split(/\r?\n/).filter((line) => line.startsWith('data:'))
            .map((line) => line.slice(5).replace(/^ /, '')).join('\n');
          if (!data) continue;
          if (data === '[DONE]') { completed = true; return; }
          yield JSON.parse(data);
        }
        if (done) {
          if (buffer.trim()) throw new Error('Incomplete event stream');
          completed = true;
          return;
        }
      }
    } finally {
      if (!completed) await reader.cancel().catch(() => {});
      reader.releaseLock();
    }
  }
}
