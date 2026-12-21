import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Client, GatewayError } from './index.js';

test('HTTP operations send gateway credentials and preserve request fields', async () => {
  const calls = [];
  const client = new Client({ baseURL: 'https://gateway.example/', apiKey: 'gateway-key', fetch: async (url, init) => {
    calls.push({ url, init });
    return Response.json({ model: 'demo', answers: {}, usage: { input_tokens: 0, output_tokens: 0 } });
  } });
  await client.chat({ model: 'demo', messages: [], temperature: 0 });
  await client.embeddings({ model: 'demo', input: 'hello' });
  await client.decide({ model: 'demo', state: 'hello', questions: {} }, { requestId: 'req-1' });
  assert.deepEqual(calls.map(({ url }) => new URL(url).pathname), ['/v1/chat/completions', '/v1/embeddings', '/v1/systemone']);
  assert.equal(calls[0].init.headers.authorization, 'Bearer gateway-key');
  assert.deepEqual(JSON.parse(calls[0].init.body), { model: 'demo', messages: [], temperature: 0, stream: false });
  assert.equal(calls[2].init.headers['x-request-id'], 'req-1');
});

test('gateway errors retain status and request ID', async () => {
  const client = new Client({ baseURL: 'https://gateway.example', fetch: async () => Response.json(
    { error: { message: 'unavailable' } }, { status: 503, headers: { 'x-request-id': 'req-2' } },
  ) });
  await assert.rejects(client.embeddings({ model: 'demo', input: 'x' }), (error) =>
    error instanceof GatewayError && error.status === 503 && error.requestId === 'req-2' && error.message === 'unavailable');
});

test('streaming handles split UTF-8, split frames, comments and completion', async () => {
  const bytes = new TextEncoder().encode(': keepalive\r\n\r\ndata: {"text":"café"}\r\n\r\ndata: [DONE]\r\n\r\n');
  const body = new ReadableStream({ start(controller) {
    for (const byte of bytes) controller.enqueue(Uint8Array.of(byte));
    controller.close();
  } });
  const client = new Client({ baseURL: 'https://gateway.example', fetch: async () => new Response(body) });
  const result = [];
  for await (const item of client.streamChat({ model: 'demo', messages: [] })) result.push(item);
  assert.deepEqual(result, [{ text: 'café' }]);
});

test('stopping a stream cancels its reader', async () => {
  let canceled = false;
  const body = new ReadableStream({ start(controller) {
    controller.enqueue(new TextEncoder().encode('data: {"x":1}\n\n'));
  }, cancel() { canceled = true; } });
  const client = new Client({ baseURL: 'https://gateway.example', fetch: async () => new Response(body) });
  for await (const item of client.streamChat({ model: 'demo', messages: [] })) {
    assert.deepEqual(item, { x: 1 });
    break;
  }
  assert.equal(canceled, true);
});
