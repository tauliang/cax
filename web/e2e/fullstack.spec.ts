import { execFile } from 'node:child_process';
import { writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { expect, test, type Locator, type Page, type Response } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import type { components } from '../src/api/generated';

type Schema = components['schemas'];
const loginGov = process.env.CAX_TEST_PROVIDER === 'logingov';
const signInLabel = loginGov ? 'Sign in with Login.gov sandbox' : 'Sign in with ID.me sandbox';
const fixtureHeading = loginGov ? 'Local Login.gov fixture — not real Login.gov' : 'Local OIDC fixture — not real ID.me';
const portal = process.env.CAX_FULLSTACK_URL ?? 'http://cax.localhost:8080';
const retirementAgency = process.env.CAX_AGENCY_A_PUBLIC_URL ?? 'http://agency-a.localhost:8082';
const healthAgency = process.env.CAX_AGENCY_B_PUBLIC_URL ?? 'http://agency-b.localhost:8083';
const fixtureIssuer = process.env.FIXTURE_ISSUER ?? 'http://127.0.0.1:8089';
const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
const execute = promisify(execFile);
const names = { retirement: 'Retirement Services Demo', health: 'Health Coverage Demo', fafsa: 'FAFSA Application Demo', 'irs-tax': 'IRS Tax Records Demo' } as const;
type Service = keyof typeof names;

// Real CAX, gateway, PostgreSQL-backed agencies, mTLS, and local synthetic OIDC.
// No HTTP responses are mocked. This is not real ID.me sandbox acceptance.
// Source dedicated local.env (operator keys/config/tokens) before enabling.
test.skip(process.env.CAX_FULLSTACK !== '1', 'Requires enabled running local services and dedicated agency databases.');
test.describe.configure({ mode: 'serial' });
const network = { completed_requests: 0, unmeasured_requests: 0, request_header_bytes: 0, request_body_bytes: 0, response_header_bytes: 0, response_body_bytes: 0, total_http_bytes: 0 };
const measurements: Promise<void>[] = [];
function measure(page: Page) {
  if (!process.env.CAX_NETWORK_SUMMARY) return;
  page.on('requestfinished', request => {
    measurements.push(request.sizes().then(size => {
      network.completed_requests++;
      network.request_header_bytes += size.requestHeadersSize;
      network.request_body_bytes += size.requestBodySize;
      network.response_header_bytes += size.responseHeadersSize;
      network.response_body_bytes += size.responseBodySize;
      network.total_http_bytes += size.requestHeadersSize + size.requestBodySize + size.responseHeadersSize + size.responseBodySize;
    }).catch(() => { network.unmeasured_requests++; }));
  });
}
test.afterAll(async () => {
  if (process.env.CAX_FULLSTACK !== '1' || !process.env.CAX_NETWORK_SUMMARY) return;
  await Promise.all(measurements);
  await writeFile(process.env.CAX_NETWORK_SUMMARY, JSON.stringify(network, null, 2) + '\n', { mode: 0o600 });
});
async function activate(control: Locator) {
  await expect(control).toBeEnabled(); await control.focus(); await control.press('Enter');
}
function matches(response: Response, path: string, method = 'GET') {
  const url = new URL(response.url());
  return url.origin === portal && url.pathname === path && response.request().method() === method;
}
async function operator(agency: 'agency-a' | 'agency-b' | 'agency-c' | 'agency-d', operation: 'enroll' | 'review' | 'grant', args: string[]) {
  try {
    await execute(process.env.CAX_DEMOCTL ?? resolve(repository, 'bin/democtl'), ['--agency', agency, operation, ...args], {
      cwd: repository, env: { ...process.env, CAX_MODE: 'local' }, timeout: 20_000, maxBuffer: 65_536,
    });
  } catch {
    throw new Error('Local operator ' + operation + ' failed for ' + agency + '. Build democtl and source the dedicated deployment environment.');
  }
}
async function signin(page: Page, person: 'A' | 'B') {
  await page.goto(portal + '/');
  await activate(page.getByRole('link', { name: signInLabel }));
  await expect(page.getByRole('heading', { name: fixtureHeading })).toBeVisible();
  const auth = new URL(page.url());
  expect(auth.origin).toBe(new URL(fixtureIssuer).origin);
  expect(auth.pathname).toBe('/authorize');
  expect(auth.searchParams.get('response_type')).toBe('code');
  expect(auth.searchParams.get('scope')?.split(' ').sort()).toEqual(loginGov ? ['openid'] : ['fixture', 'openid']);
  if (loginGov) {
    expect(auth.searchParams.get('acr_values')).toBe('urn:acr.login.gov:auth-only');
    expect(auth.searchParams.get('prompt')).toBe('select_account');
    expect(auth.searchParams.has('code_challenge')).toBe(false);
  } else {
    expect(auth.searchParams.get('code_challenge_method')).toBe('S256');
    expect(auth.searchParams.get('code_challenge')).toMatch(/^[A-Za-z0-9_-]{43}$/);
  }
  expect(auth.searchParams.get('state')).toMatch(/^[A-Za-z0-9_-]{32,128}$/);
  expect(auth.searchParams.get('nonce')).toMatch(/^[A-Za-z0-9_-]{32,128}$/);
  await activate(page.getByRole('button', { name: 'Sign in as Person ' + person }));
  await expect(page).toHaveURL(portal + '/my-services');
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
  await expect(page.getByText('No services connected. Explore below and choose what to check.')).toBeVisible();
  for (const name of Object.values(names)) await expect(page.getByRole('checkbox', { name: 'Select ' + name })).not.toBeChecked();
}
async function connect(page: Page, services: Service[]) {
  for (const service of services) {
    const checkbox = page.getByRole('checkbox', { name: 'Select ' + names[service] });
    await checkbox.focus(); await checkbox.press('Space');
  }
  const consent = page.waitForResponse(response => matches(response, '/api/consents', 'POST'));
  const dashboard = page.waitForResponse(response => matches(response, '/api/my-services'));
  await activate(page.getByRole('button', { name: 'Allow selected status checks' }));
  const result = await consent;
  expect(result.status()).toBe(200);
  expect(result.request().postDataJSON()).toEqual({ service_ids: services, purpose: 'status' });
  expect(result.request().headers()['x-csrf-token']).toBeTruthy();
  const checked = await dashboard;
  expect(checked.status()).toBe(200);
  for (const service of services) await expect(page.getByRole('button', { name: 'Disconnect ' + names[service] })).toBeVisible();
  return await checked.json() as Schema['Dashboard'];
}
async function submit(page: Page, service: Service) {
  await activate(page.getByRole('button', { name: 'Request access to ' + names[service] }));
  await expect(page.getByRole('dialog')).toContainText(names[service]);
  await expect(page.getByRole('button', { name: 'Go back' })).toBeFocused();
  const sent = page.waitForResponse(response => matches(response, '/api/services/' + service + '/requests', 'POST'));
  await activate(page.getByRole('button', { name: 'Confirm request access' }));
  const result = await sent;
  expect(result.status()).toBe(200);
  expect(result.request().postDataJSON()).toEqual({ confirmed: true, purpose: 'request_access' });
  expect(result.request().headers()['idempotency-key']?.length).toBeGreaterThanOrEqual(16);
  const record: Schema['AccessRequest'] = await result.json();
  expect(record.service_id).toBe(service); expect(record.state).toBe('pending');
  await expect(page.getByText('Request pending', { exact: true })).toBeVisible();
  return record;
}
async function refresh(page: Page) {
  const refreshed = page.waitForResponse(response => matches(response, '/api/my-services'));
  await activate(page.getByRole('button', { name: 'Refresh statuses' }));
  expect((await refreshed).status()).toBe(200);
}
async function launch(page: Page, service: Service, agency: string) {
  await activate(page.getByRole('button', { name: 'Open ' + names[service] }));
  await expect(page.getByRole('dialog')).toContainText(names[service]);
  const permission = page.waitForResponse(response => matches(response, '/api/services/' + service + '/launch', 'POST'));
  await activate(page.getByRole('button', { name: 'Confirm launch' }));
  expect((await permission).status()).toBe(200);
  await expect(page).toHaveURL(agency + '/resource');
  await expect(page.getByRole('heading', { name: 'Demonstration resource' })).toBeVisible();
  await expect(page.getByText('This is a simulated agency service containing synthetic data only.')).toBeVisible();
}
async function axe(page: Page) {
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze();
  expect(result.violations.filter(item => item.impact === 'serious' || item.impact === 'critical')).toEqual([]);
}

test('real local stack: anonymous five-bundle discovery', async ({ page }) => {
  const origins = new Set<string>();
  page.on('request', request => origins.add(new URL(request.url()).origin));
  const response = await page.goto(portal + '/');
  expect(response?.status()).toBe(200);
  for (const name of ['Retirement demo recommendations', 'College Student Demo', 'Veteran Demo', 'Parent/Caregiver Demo', 'Job Transition Demo']) {
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
  }
  const catalogResponse = await page.request.get(portal + '/api/catalog');
  expect(catalogResponse.status()).toBe(200);
  const catalog: Schema['Catalog'] = await catalogResponse.json();
  expect(catalog.bundles.map(bundle => bundle.id).sort()).toEqual(['college-student-demo', 'job-transition-demo', 'parent-caregiver-demo', 'retirement-demo', 'veteran-demo']);
  expect([...origins]).toEqual([portal]);
});

test('real local stack: legacy v3 catalog after restart', async ({ page }) => {
  test.skip(process.env.CAX_EXPECT_LEGACY_V3 !== '1', 'Requires an owned populated v3 deployment.');
  await page.goto(portal + '/');
  await expect(page.getByRole('heading', { name: 'College Student Demo', exact: true })).toBeVisible();
  const response = await page.request.get(portal + '/api/catalog');
  expect(response.status()).toBe(200);
  const catalog: Schema['Catalog'] = await response.json();
  expect(catalog.bundles.map(bundle => bundle.id)).toEqual(['retirement-demo', 'college-student-demo']);
  expect(catalog.services.map(service => service.id)).toEqual(['retirement', 'health', 'fafsa', 'irs-tax']);
});

test('real local stack: public catalog and cancelled OIDC sign-in remain private', async ({ page }) => {
  measure(page);
  const privateQueries: string[] = [];
  page.on('request', request => { if (new URL(request.url()).pathname === '/api/my-services') privateQueries.push(request.method()); });
  const loaded = await page.goto(portal + '/');
  expect(loaded?.headers()['cache-control']).toContain('no-store');
  await expect(page.getByRole('heading', { name: 'Explore services' })).toBeVisible();
  await expect(page.getByRole('link', { name: signInLabel })).toBeVisible();
  const response = await page.request.get(portal + '/api/catalog');
  expect(response.status()).toBe(200);
  const catalog: Schema['Catalog'] = await response.json();
  expect(catalog.services.map(service => service.id).sort()).toEqual(['fafsa', 'health', 'irs-tax', 'retirement']);
  expect(catalog.services.every(service => service.simulation)).toBe(true);
  await axe(page);
  await page.getByRole('checkbox', { name: 'Select Retirement Services Demo' }).check();
  expect(privateQueries).toHaveLength(0);
  await activate(page.getByRole('link', { name: signInLabel }));
  await expect(page.getByRole('heading', { name: fixtureHeading })).toBeVisible();
  await activate(page.getByRole('button', { name: 'Cancel', exact: true }));
  await expect(page.getByRole('link', { name: signInLabel })).toBeVisible();
  expect(new URL(page.url()).origin).toBe(portal);
  expect(new URL(page.url()).searchParams.has('code')).toBe(false);
  await expect(page.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
  expect(privateQueries).toHaveLength(0);
});

test('real local stack: isolated people, pending request rediscovery, cancellation, approval, launches, revocation, and logout', async ({ browser }) => {
  await operator('agency-b', 'enroll', ['--person', 'person-a', '--state', 'active']);
  const first = await browser.newContext({ baseURL: portal });
  const second = await browser.newContext({ baseURL: portal });
  const a = await first.newPage(); const b = await second.newPage();
  measure(a); measure(b);
  try {
    await signin(a, 'A'); await connect(a, ['retirement', 'health']);
    await expect(a.getByRole('button', { name: 'Open Health Coverage Demo' })).toBeVisible();
    const created = await submit(a, 'retirement');
    const firstLogout = a.waitForResponse(response => matches(response, '/api/logout', 'POST'));
    await activate(a.getByRole('button', { name: 'Sign out' }));
    expect((await firstLogout).status()).toBe(204);
    await expect(a.getByRole('link', { name: signInLabel })).toBeVisible();
    await signin(a, 'A');
    const rediscovered = await connect(a, ['retirement', 'health']);
    expect(rediscovered.statuses.find(status => status.service_id === 'retirement')?.request_ref).toBe(created.id);
    const checkedPending = a.waitForResponse(response => matches(response, '/api/services/retirement/requests/' + created.id));
    await activate(a.getByRole('button', { name: 'Check request for Retirement Services Demo' }));
    const persisted = await checkedPending;
    expect(persisted.status()).toBe(200);
    expect(await persisted.json()).toMatchObject({ id: created.id, service_id: 'retirement', state: 'pending', created_at: created.created_at });
    await expect(a.getByText('Request pending', { exact: true })).toBeVisible();
    await signin(b, 'B'); await connect(b, ['retirement', 'health']);
    await expect(b.getByRole('button', { name: 'Open Health Coverage Demo' })).toHaveCount(0);
    await expect(b.getByRole('button', { name: 'Check request for Retirement Services Demo' })).toHaveCount(0);
    const otherRequest = portal + '/api/services/retirement/requests/' + encodeURIComponent(created.id);
    expect((await b.request.get(otherRequest)).status()).toBe(404);
    const session: Schema['Session'] = await (await b.request.get(portal + '/api/session')).json();
    expect(Object.keys(session).sort()).toEqual(['authenticated', 'csrf_token', 'expires_at']);
    expect((await b.request.delete(otherRequest, { headers: { Origin: portal, 'X-CSRF-Token': session.csrf_token } })).status()).toBe(404);
    const cancelled = await submit(b, 'health');
    await activate(b.getByRole('button', { name: 'Cancel request for Health Coverage Demo' }));
    await expect(b.getByText('Request cancelled', { exact: true })).toBeVisible();
    const replacement = await submit(b, 'health');
    expect(replacement.id).not.toBe(cancelled.id);
    await activate(b.getByRole('button', { name: 'Cancel request for Health Coverage Demo' }));
    await expect(b.getByText('Request cancelled', { exact: true })).toBeVisible();
    await operator('agency-a', 'review', ['--request-id', created.id, '--decision', 'approve', '--operator', 'e2e']);
    await refresh(a);
    await expect(a.getByRole('button', { name: 'Open Retirement Services Demo' })).toBeVisible();
    await activate(a.getByRole('button', { name: 'Check request for Retirement Services Demo' }));
    await expect(a.getByText('Request approved', { exact: true })).toBeVisible();
    await axe(a); await launch(a, 'retirement', retirementAgency);
    await a.goto(portal + '/'); await connect(a, ['retirement']);
    await expect(a.getByRole('button', { name: 'Open Retirement Services Demo' })).toBeVisible();
    await operator('agency-a', 'grant', ['--person', 'person-a', '--state', 'revoked', '--operator', 'e2e']);
    // Retain the cached active tile: the next protected check must be fresh.
    await activate(a.getByRole('button', { name: 'Open Retirement Services Demo' }));
    const denied = a.waitForResponse(response => matches(response, '/api/services/retirement/launch', 'POST'));
    await activate(a.getByRole('button', { name: 'Confirm launch' }));
    expect((await denied).status()).toBe(403);
    await expect(a.getByRole('alert')).toBeVisible();
    await expect(a.getByRole('button', { name: 'Open Retirement Services Demo' })).toHaveCount(0);
    expect((await a.request.get(retirementAgency + '/resource')).status()).toBe(403);
    await a.goto(portal + '/'); await connect(a, ['health']); await launch(a, 'health', healthAgency);
    await a.goto(portal + '/');
    const logout = a.waitForResponse(response => matches(response, '/api/logout', 'POST'));
    await activate(a.getByRole('button', { name: 'Sign out' })); expect((await logout).status()).toBe(204);
    await expect(a.getByRole('link', { name: signInLabel })).toBeVisible();
    expect((await a.request.get(healthAgency + '/resource')).status()).toBe(403);
    expect((await a.request.get(portal + '/api/my-services')).status()).toBe(401);
    expect((await (await b.request.get(portal + '/api/session')).json()).authenticated).toBe(true);
    // Reuse the same browser for the other synthetic person after sign-out.
    await signin(a, 'B'); await connect(a, ['health']);
    await expect(a.getByRole('button', { name: 'Open Health Coverage Demo' })).toHaveCount(0);
    expect((await a.request.get(healthAgency + '/resource')).status()).toBe(403);
    expect(await a.evaluate(() => ({ local: localStorage.length, session: sessionStorage.length }))).toEqual({ local: 0, session: 0 });
    await activate(a.getByRole('button', { name: 'Sign out' }));
    await expect(a.getByRole('link', { name: signInLabel })).toBeVisible();
    await expect(a.getByRole('checkbox', { name: 'Select Health Coverage Demo' })).not.toBeChecked();
    await activate(b.getByRole('button', { name: 'Sign out' }));
    await expect(b.getByRole('link', { name: signInLabel })).toBeVisible();
  } finally { await first.close(); await second.close(); }
});


test('college student bundle: isolated consent, requests, approval, launch and revocation', async ({ page }) => {
  await page.goto(portal + '/');
  await expect(page.getByRole('heading', { name: 'College Student Demo', exact: true })).toBeVisible();
  for (const agency of ['agency-c', 'agency-d'] as const) await operator(agency, 'enroll', ['--person', 'person-a', '--state', 'unconnected']);
  await operator('agency-b', 'enroll', ['--person', 'person-a', '--state', 'active']);
  await signin(page, 'A');
  const college = page.getByRole('article', { name: 'College Student Demo', exact: true });
  await college.getByRole('checkbox', { name: 'Recommend FAFSA Application Demo' }).check();
  await college.getByRole('checkbox', { name: 'Recommend IRS Tax Records Demo' }).check();
  await activate(college.getByRole('button', { name: 'Use selected recommendations' }));
  await page.getByRole('checkbox', { name: 'Select Health Coverage Demo' }).check();
  await page.getByRole('checkbox', { name: 'Select Retirement Services Demo' }).check();
  const granted = page.waitForResponse(response => matches(response, '/api/consents', 'POST'));
  const dashboard = page.waitForResponse(response => matches(response, '/api/my-services'));
  await activate(page.getByRole('button', { name: 'Allow selected status checks' }));
  expect((await granted).status()).toBe(200);
  const statuses: Schema['Dashboard'] = await (await dashboard).json();
  expect(statuses.statuses.map(status => status.service_id).sort()).toEqual(['fafsa', 'health', 'irs-tax', 'retirement']);
  for (const [service, agency] of [['fafsa','agency-c'],['irs-tax','agency-d']] as const) {
    const pending = await submit(page, service);
    const cancel = page.waitForResponse(response => matches(response, '/api/services/' + service + '/requests/' + pending.id, 'DELETE'));
    await activate(page.getByRole('button', { name: 'Cancel request for ' + names[service] }));
    expect((await cancel).status()).toBe(200);
    await expect(page.getByText('Request cancelled', { exact: true })).toBeVisible();
    await activate(page.getByRole('button', { name: 'Request access to ' + names[service] }));
    const resubmitted = page.waitForResponse(response => matches(response, '/api/services/' + service + '/requests', 'POST'));
    await activate(page.getByRole('button', { name: 'Confirm request access' }));
    const request: Schema['AccessRequest'] = await (await resubmitted).json();
    await operator(agency, 'review', ['--request-id', request.id, '--decision', 'approve', '--operator', 'college-e2e']);
    await refresh(page);
    const agencyURL = new URL(portal); agencyURL.hostname = agency + '.localhost'; agencyURL.port = String(Number(new URL(portal).port) + (agency === 'agency-c' ? 4 : 5));
    await launch(page, service, agencyURL.origin);
    await page.goto(portal + '/my-services');
    await connect(page, ['fafsa', 'irs-tax']);
    await operator(agency, 'grant', ['--person', 'person-a', '--state', 'revoked', '--operator', 'college-e2e']);
    await refresh(page);
    await expect(page.getByRole('button', { name: 'Open ' + names[service] })).toHaveCount(0);
  }
  // A reload clears browser selections; grant new bundle-owned connections for
  // a separate disconnection assertion while manually connected health stays.
  await page.goto(portal + '/my-services');
  await college.getByRole('checkbox', { name: 'Recommend FAFSA Application Demo' }).check();
  await college.getByRole('checkbox', { name: 'Recommend IRS Tax Records Demo' }).check();
  await activate(college.getByRole('button', { name: 'Use selected recommendations' }));
  await page.getByRole('checkbox', { name: 'Select Health Coverage Demo' }).check();
  await activate(page.getByRole('button', { name: 'Allow selected status checks' }));
  await expect(page.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toBeVisible();
  await activate(college.getByRole('button', { name: 'Deactivate bundle' }));
  await expect(page.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Disconnect IRS Tax Records Demo' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Disconnect Health Coverage Demo' })).toBeVisible();
  await axe(page);
  await activate(page.getByRole('button', { name: 'Sign out' }));
  await expect(page.getByRole('link', { name: signInLabel })).toBeVisible();
});
