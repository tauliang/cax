export type Fetcher = typeof fetch;
export class APIError extends Error {
  constructor(public readonly status: number, public readonly verificationHandle?: string) { super('The service could not complete this operation.'); }
}
export async function api<T>(fetcher: Fetcher, path: string, options: { method?: 'GET' | 'POST' | 'PUT' | 'DELETE'; csrf?: string; body?: unknown; key?: string; operation?: {intent: 'new' | 'retry'; generation: number} } = {}): Promise<T> {
  const headers = new Headers({ Accept: 'application/json' });
  if (options.csrf) headers.set('X-CSRF-Token', options.csrf);
  if (options.body !== undefined) headers.set('Content-Type', 'application/json');
  if(options.operation){headers.set('X-CAX-Operation-Intent',options.operation.intent);headers.set('X-CAX-Operation-Generation',String(options.operation.generation));}
  if (options.key) headers.set('Idempotency-Key', options.key);
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 15_000);
  try {
    const result = await fetcher(path, { method: options.method ?? 'GET', headers, credentials: 'same-origin', cache: 'no-store', signal: controller.signal, body: options.body === undefined ? undefined : JSON.stringify(options.body) });
    if (!result.ok) {
      let handle: string | undefined;
      if(result.status===403) {
        try { const value=await result.json() as {code?:unknown;verification_handle?:unknown}; if(value.code==='assurance_required' && typeof value.verification_handle==='string' && /^[A-Za-z0-9._~-]{32,128}$/.test(value.verification_handle)) handle=value.verification_handle; } catch { /* Only a valid opaque handle is retained. */ }
      }
      throw new APIError(result.status,handle);
    }
    if (result.status === 204) return undefined as T;
    return await result.json() as T;
  } finally { clearTimeout(timer); }
}
