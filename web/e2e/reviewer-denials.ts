import { readFile } from 'node:fs/promises';
import { randomUUID } from 'node:crypto';
import { expect, type APIRequestContext, type Page } from '@playwright/test';

// These are the privileged reviewer operations. POST /session is credential
// authentication and is intentionally exercised separately.
const routes = [
  ['GET', '/api/reviewer/session'],
  ['DELETE', '/api/reviewer/session'],
  ['GET', '/api/reviewer/requests'],
  ['GET', '/api/reviewer/v2/requests/{id}'],
  ['POST', '/api/reviewer/requests/{id}/decision', { decision: 'approve' }],
  ['POST', '/api/reviewer/v2/requests/{id}/decision', { decision: 'approve', expected_version: 1, idempotency_key: 'citizen-negative-case' }],
  ['GET', '/api/reviewer/v2/grants'],
  ['POST', '/api/reviewer/v2/grants/{id}/decision', { decision: 'revoke', expected_version: 1, idempotency_key: 'citizen-negative-grant' }],
  ['POST', '/api/reviewer/identities', { id: 'citizen-negative', password: 'synthetic invalid role password', roles: ['agency-admin'] }],
] as const;

export async function expectEveryReviewerRouteDeniesCitizen(page: Page, portal: string, reviewer: string, requestID: string, accountID: string) {
  const openapi = await readFile(new URL('../../api/reviewer.yaml', import.meta.url), 'utf8');
  let route = '';
  const operations: string[] = [];
  for (const line of openapi.split('\n')) {
    const path = /^  (\/api\/reviewer\/[^:]+):$/.exec(line);
    if (path) route = path[1];
    const method = /^    (get|post|put|patch|delete):$/.exec(line);
    if (method && route) operations.push(method[1].toUpperCase() + ' ' + route);
    if (/^[^\s]/.test(line)) route = '';
  }
  expect([...operations].sort()).toEqual([...routes.map(([method, path]) => method + ' ' + path), 'POST /api/reviewer/session'].sort());

  const context = page.context();
  const portalSession = await page.request.get(portal + '/api/session');
  expect((await portalSession.json()).authenticated).toBe(true);
  const cookies = await context.cookies(portal);
  expect(cookies.length > 0).toBe(true);
  const reviewerDomain = new URL(reviewer).hostname;
  let results: { status: number; denied: boolean; noStore: boolean }[];
  try {
    // Deliberately copy CAX's own cookies to the isolated reviewer host. They
    // stay inside this test browser and must never grant a reviewer session.
    await context.addCookies(cookies.map(cookie => ({ ...cookie, domain: reviewerDomain })));
    await page.goto(reviewer);
    await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
    results = await page.evaluate(async ({ routes, requestID, accountID }) => {
      return Promise.all(routes.map(async ([method, template, body]) => {
        const id = template.includes('/grants/') ? accountID : requestID;
        const path = template.replace('{id}', encodeURIComponent(id));
        const response = await fetch(path, {
          method, body: body ? JSON.stringify(body) : undefined, redirect: 'error',
          headers: { 'Content-Type': 'application/json', 'X-Role': 'agency-admin', 'X-Agency-ID': 'agency-b', 'X-CSRF-Token': 'forged' },
        });
        return { status: response.status, denied: (await response.text()).trim() === 'Unauthorized', noStore: (response.headers.get('Cache-Control') ?? '').includes('no-store') };
      }));
    }, { routes, requestID, accountID });
  } catch {
    throw new Error('Citizen reviewer route matrix failed. Inspect the protected route contract without dumping browser state.');
  } finally {
    await context.clearCookies({ domain: reviewerDomain });
  }
  for (const [index, [method, path]] of routes.entries()) {
    expect(results[index], method + ' ' + path).toEqual({ status: 401, denied: true, noStore: true });
  }
}

// Read through a separate reviewer session; never pass its cookies or CSRF
// material to the citizen browser. Return only the chosen agency-local target
// and a stable comparison snapshot.
export async function reviewerControl(request: APIRequestContext, reviewer: string, credentialFile: string, requestID: string) {
  try {
    const { id, password } = JSON.parse(await readFile(credentialFile, 'utf8'));
    const login = await request.post(reviewer + '/api/reviewer/session', { headers: { Origin: reviewer }, data: { id, password } });
    if (login.status() !== 200) throw new Error();
    const csrf = (await login.json()).csrf;
    const get = (path: string) => request.get(reviewer + path, { headers: { 'X-CSRF-Token': csrf } });
    const queue = await get('/api/reviewer/requests');
    const detail = await get('/api/reviewer/v2/requests/' + encodeURIComponent(requestID));
    if (!queue.ok() || !detail.ok()) throw new Error();
    const items = (await queue.json()).items;
    const accountID = items.find((item: { id: string }) => item.id === requestID)?.account_id;
    if (!accountID) throw new Error();
    const snapshot = async () => {
      const detail = await get('/api/reviewer/v2/requests/' + encodeURIComponent(requestID));
      const grants = await get('/api/reviewer/v2/grants');
      if (!detail.ok() || !grants.ok()) throw new Error('Owning reviewer could not read back request and grant state.');
      const d = await detail.json();
      const g = ((await grants.json()).items ?? []).find((grant: { account_id: string }) => grant.account_id === accountID);
      return { state: d.state, version: d.version, grant: g?.state ?? 'none', grantVersion: g?.version ?? null };
    };
    const approve = async (schedule?: { starts_at: string; expires_at: string }) => {
      const current = await snapshot();
      if (current.state !== 'pending') throw new Error('The approval requires a pending synthetic request.');
      const response = await request.post(reviewer + '/api/reviewer/v2/requests/' + encodeURIComponent(requestID) + '/decision', {
        headers: { Origin: reviewer, 'X-CSRF-Token': csrf },
        data: { decision: 'approve', expected_version: current.version, idempotency_key: randomUUID(), schedule },
      });
      return response.status();
    };
    const revoke = async () => {
      const current = await snapshot();
      if (current.grant !== 'active' || !Number.isSafeInteger(current.grantVersion)) {
        throw new Error('Revocation requires an active synthetic grant.');
      }
      const result = await request.post(reviewer + '/api/reviewer/v2/grants/' + encodeURIComponent(accountID) + '/decision', {
        headers: { Origin: reviewer, 'X-CSRF-Token': csrf },
        data: { decision: 'revoke', expected_version: current.grantVersion, idempotency_key: randomUUID() },
      });
      return result.status();
    };
    const payloads = async () => {
      const responses = [queue, detail, await get('/api/reviewer/v2/grants')];
      if (responses.some(response => !response.ok())) throw new Error('Reviewer privacy capture failed.');
      return Promise.all(responses.map(response => response.text()));
    };
    return { accountID, snapshot, approve, revoke, payloads };
  } catch {
    throw new Error('Prepare a synthetic request visible to the separate owning reviewer before running the citizen matrix.');
  }
}
