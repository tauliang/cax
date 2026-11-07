import { afterEach, expect, it, vi } from 'vitest';
import { api } from './client';
afterEach(() => vi.useRealTimers());
it('bounds a stalled HTTP operation without automatically resubmitting it', async () => {
  vi.useFakeTimers();
  let signal: AbortSignal | undefined;
  const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
    signal = init?.signal ?? undefined;
    signal?.addEventListener('abort', () => reject(new DOMException('Timed out', 'AbortError')));
  }));
  const result = api(fetcher, '/api/services/retirement/requests', { method: 'POST', csrf: 'csrf', key: 'logical-request-key', body: { confirmed: true, purpose: 'request_access' } }).catch(cause => cause);
  await vi.advanceTimersByTimeAsync(15_000);
  expect(signal?.aborted).toBe(true);
  expect(await result).toMatchObject({ name: 'AbortError' });
  expect(fetcher).toHaveBeenCalledTimes(1);
});
it('retains only an opaque verification handle from a safe assurance error', async () => {
 const result=await api(async()=>new Response(JSON.stringify({code:'assurance_required',verification_handle:'h'.repeat(43),subject:'must-not-copy'}),{status:403}),'/api/services/retirement/launch').catch(cause=>cause);
 expect(result).toMatchObject({verificationHandle:'h'.repeat(43)});
 expect(result).not.toHaveProperty('subject');
});
