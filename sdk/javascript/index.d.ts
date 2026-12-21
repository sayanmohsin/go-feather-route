export type JSONValue = null | boolean | number | string | JSONValue[] | { [key: string]: JSONValue };
export interface RequestOptions { signal?: AbortSignal; requestId?: string }
export interface ClientOptions { baseURL: string; apiKey?: string; fetch?: typeof fetch }
export interface ChatRequest { model: string; messages: JSONValue[]; [key: string]: JSONValue }
export interface EmbeddingsRequest { model: string; input: JSONValue; [key: string]: JSONValue }
export interface DecisionQuestion { type: 'choice' | 'noul' | 'score'; instructions?: JSONValue; criteria?: JSONValue }
export interface DecisionRequest { model: string; state: JSONValue; questions: Record<string, DecisionQuestion> }
export interface DecisionResponse { model: string; answers: Record<string, JSONValue>; usage: { input_tokens: number; output_tokens: number } }
export class GatewayError extends Error { status: number; requestId: string | null }
export class Client {
  constructor(options: ClientOptions);
  chat(request: ChatRequest, options?: RequestOptions): Promise<JSONValue>;
  embeddings(request: EmbeddingsRequest, options?: RequestOptions): Promise<JSONValue>;
  decide(request: DecisionRequest, options?: RequestOptions): Promise<DecisionResponse>;
  streamChat(request: ChatRequest, options?: RequestOptions): AsyncGenerator<JSONValue>;
}
