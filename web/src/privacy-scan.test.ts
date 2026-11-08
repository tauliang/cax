import { describe, expect, it } from 'vitest';
import { collectResponseBody, findCanaryNames } from '../e2e/privacy-scan';

describe('privacy response scan', () => {
  it('detects a planted canary and reports only its fixed name', () => {
    expect(findCanaryNames(['clean surface', '{"unsafe":"fixture-canary-value"}'], {
      provider_subject: 'fixture-canary-value', absent: 'not-present', empty: '',
    })).toEqual(['provider_subject']);
  });
  it('fails when a response body cannot be read', async () => {
    const bodies: string[] = [];
    expect(await collectResponseBody(() => Promise.reject(new Error('unreadable')), bodies)).toBe(false);
    expect(bodies).toEqual([]);
  });
  it('retains a readable response for marker scanning', async () => {
    const bodies: string[] = [];
    expect(await collectResponseBody(() => Promise.resolve('canary'), bodies)).toBe(true);
    expect(bodies).toEqual(['canary']);
  });
});

it('reports only a fixed route category, never path identifiers or query strings', async () => {
  const { privacyRoute } = await import('../e2e/privacy-scan');
  expect(privacyRoute('http://cax.localhost/api/services/retirement/launch?token=private')).toBe('launch');
  expect(privacyRoute('http://cax.localhost/api/services/private-id/requests/secret')).toBe('other');
});

it('counts unreadable response bodies and marks the scan partial', async () => {
  const { summarizeBodyCoverage } = await import('../e2e/privacy-scan');
  const result = summarizeBodyCoverage([{ok:true,status:200,method:'GET',route:'session'}, {ok:false,status:200,method:'POST',route:'launch'}]);
  expect(result).toEqual({attempted:2,readable:1,unreadable:1,complete:false,unreadable_by_type:{'POST 200 launch':1}});
});

it('forwards the real launch response only after capturing its exact body', async () => {
  const { forwardLaunchResponse } = await import('../e2e/privacy-scan');
  const bytes = Buffer.from('{"url":"synthetic"}');
  const response = { body: async () => bytes };
  let fulfilled: unknown;
  const route = { fetch: async () => response, fulfill: async (value: unknown) => { fulfilled = value; } };
  const bodies: string[] = [];
  await forwardLaunchResponse(route as never, bodies);
  expect(bodies).toEqual([bytes.toString('utf8')]);
  expect(fulfilled).toEqual({response,body:bytes});
});

it('does not fulfill a launch when its upstream body cannot be read', async () => {
  const { forwardLaunchResponse } = await import('../e2e/privacy-scan');
  let fulfilled = false;
  const route = { fetch: async () => ({body: async () => {throw new Error('unreadable');}}), fulfill: async () => {fulfilled=true;} };
  await expect(forwardLaunchResponse(route as never, [])).rejects.toThrow();
  expect(fulfilled).toBe(false);
});
