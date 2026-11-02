import { execFile } from 'node:child_process';
import { readFile, writeFile } from 'node:fs/promises';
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
const agencyDsn: Record<string, string> = { 'agency-a': 'CAX_AGENCY_A_DSN', 'agency-b': 'CAX_AGENCY_B_DSN', 'agency-c': 'CAX_AGENCY_C_DSN', 'agency-d': 'CAX_AGENCY_D_DSN' };

// Real CAX, gateway, PostgreSQL-backed agencies, mTLS, and local synthetic OIDC.
// Responses use real handlers; the retry-loss test deliberately drops completed responses.
// This is not real ID.me or Login.gov sandbox acceptance.
// Source dedicated local.env (operator keys/config/tokens) before enabling.
test.skip(process.env.CAX_FULLSTACK !== '1', 'Requires enabled running local services and dedicated agency databases.');
test.describe.configure({ mode: 'serial' });
test.afterEach(async () => {
  if (process.env.CAX_FULLSTACK !== '1') return;
  for (const agency of Object.keys(agencyDsn)) {
    await resetPerson(agency as keyof typeof agencyDsn, 'person-a');
    await resetPerson(agency as keyof typeof agencyDsn, 'person-b');
  }
});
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
async function tabActivate(page: Page, control: Locator) {
 await expect(control).toBeEnabled();
 for(let i=0;i<100 && !(await control.evaluate(el=>el===document.activeElement));i++) await page.keyboard.press('Tab');
 await expect(control).toBeFocused(); await page.keyboard.press('Enter');
}
function matches(response: Response, path: string, method = 'GET') {
  const url = new URL(response.url());
  return url.origin === portal && url.pathname === path && response.request().method() === method;
}
async function operator(agency: 'agency-a' | 'agency-b' | 'agency-c' | 'agency-d', operation: 'enroll' | 'review' | 'grant', args: string[]) {
  try {
    if(operation==='grant'){
      const selector=args.indexOf('--person')>=0?'--person':'--subject';const value=args[args.indexOf(selector)+1];
      const snapshot=await execute(process.env.CAX_DEMOCTL??resolve(repository,'bin/democtl'),['--agency',agency,'inspect',selector,value],{cwd:repository,env:{...process.env,CAX_MODE:'local'},timeout:20000,maxBuffer:65536});
      const current=JSON.parse(snapshot.stdout);args=[...args,'--expected-version',String(current.grant.version),'--idempotency-key',crypto.randomUUID()];
    }
    await execute(process.env.CAX_DEMOCTL ?? resolve(repository, 'bin/democtl'), ['--agency', agency, operation, ...args], {
      cwd: repository, env: { ...process.env, CAX_MODE: 'local' }, timeout: 20_000, maxBuffer: 65_536,
    });
  } catch {
    throw new Error('Local operator ' + operation + ' failed for ' + agency + '. Build democtl and source the dedicated deployment environment.');
  }
}
async function resetPerson(agency: keyof typeof agencyDsn, person: string) {
  try {
    const dsn = process.env[agencyDsn[agency]];
    if (!dsn) return;
    const snapshot = await execute(process.env.CAX_DEMOCTL ?? resolve(repository, 'bin/democtl'), ['--agency', agency, 'inspect', '--person', person], { cwd: repository, env: { ...process.env, CAX_MODE: 'local' }, timeout: 20_000, maxBuffer: 65_536 });
    const parsed = JSON.parse(snapshot.stdout);
    if (!parsed.account_id) return;
    const acct = String(parsed.account_id).replace(/'/g, "''");
    await execute('psql', [dsn, '-v', 'ON_ERROR_STOP=1', '-q', '-c', `BEGIN; DELETE FROM event_outbox WHERE subscription_handle IN (SELECT handle FROM subscriptions WHERE account_id='${acct}'); DELETE FROM information_responses WHERE request_id IN (SELECT id FROM requests WHERE account_id='${acct}'); DELETE FROM workflow_idempotency WHERE request_id IN (SELECT id FROM requests WHERE account_id='${acct}'); DELETE FROM idempotency WHERE account_id='${acct}'; DELETE FROM subscriptions WHERE account_id='${acct}'; DELETE FROM requests WHERE account_id='${acct}'; DELETE FROM audit WHERE account_id='${acct}'; DELETE FROM event_streams WHERE account_id='${acct}'; DELETE FROM grant_idempotency WHERE account_id='${acct}'; DELETE FROM grant_reviews WHERE account_id='${acct}'; DELETE FROM grants WHERE account_id='${acct}'; DELETE FROM reviewer_identities WHERE applicant_account_id='${acct}'; DELETE FROM subject_aliases WHERE account_id='${acct}'; DELETE FROM accounts WHERE id='${acct}'; COMMIT;`], { timeout: 30_000, maxBuffer: 65_536 });
  } catch { /* best-effort cleanup */ }
}
async function approve(page: Page, agency: 'agency-a'|'agency-b'|'agency-c'|'agency-d', service: Service, id: string, label: string) {
  const response = await page.request.get(portal + '/api/v2/services/' + service + '/requests/' + id);
  expect(response.status()).toBe(200);
  const current: Schema['AccessRequestV2'] = await response.json();
  await operator(agency, 'review', ['--request-id',id,'--decision','approve','--expected-version',String(current.version),'--idempotency-key',crypto.randomUUID(),'--operator',label]);
}
async function reviewerPage(page: Page, agency: 'agency-a'|'agency-b'|'agency-c'|'agency-d') {
  const url = new URL(portal); url.hostname = 'review-' + agency + '.localhost'; url.port = String(Number(url.port) + 20 + ['agency-a','agency-b','agency-c','agency-d'].indexOf(agency));
  const credentials = JSON.parse(await readFile(`${process.env.CAX_KEYS_DIR}/${agency}/reviewer.json`, 'utf8'));
  await page.goto(url.origin);
  try { await page.getByLabel('Reviewer ID').focus(); await page.keyboard.type(credentials.id); await page.keyboard.press('Tab'); await expect(page.getByLabel('Password')).toBeFocused(); await page.keyboard.type(credentials.password); }
  catch { throw new Error('Reviewer credential entry failed.'); }
  await page.keyboard.press('Tab'); await expect(page.getByRole('button',{name:'Sign in'})).toBeFocused(); await page.keyboard.press('Enter');
  await expect(page.getByText(/Signed in as/)).toBeVisible();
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
  await expect(page.getByRole('button',{name:'Sign out'})).toBeVisible();
  for (const service of services) {
    const checkbox = page.getByRole('checkbox', { name: 'Select ' + names[service] });
    if(!await checkbox.isChecked()){await expect(checkbox).toBeEnabled();await checkbox.focus();await checkbox.press('Space');await expect(checkbox).toBeChecked();}
  }
  await expect(page.getByRole('checkbox',{name:'Select '+names[services.at(-1)!]})).toBeChecked();
  if((await page.locator('.consent').getByText('Selected count: 0',{exact:true}).count())>0){await expect(page.getByRole('button',{name:'Disconnect '+names[services[0]]})).toBeVisible();const current=await page.request.get(portal+'/api/my-services');expect(current.status()).toBe(200);return await current.json() as Schema['Dashboard'];}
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
    const checkedPending = a.waitForResponse(response => matches(response, '/api/v2/services/retirement/requests/' + created.id));
    await activate(a.getByRole('button', { name: 'Check request for Retirement Services Demo' }));
    const persisted = await checkedPending;
    expect(persisted.status()).toBe(200);
    expect(await persisted.json()).toMatchObject({ id: created.id, state: 'pending', version: 1 });
    await expect(a.getByText('Request pending', { exact: true })).toBeVisible();
    await signin(b, 'B'); await connect(b, ['retirement', 'health']);
    await expect(b.getByRole('button', { name: 'Open Health Coverage Demo' })).toHaveCount(0);
    await expect(b.getByRole('button', { name: 'Check request for Retirement Services Demo' })).toHaveCount(0);
    const otherRequest = portal + '/api/services/retirement/requests/' + encodeURIComponent(created.id);
    expect((await b.request.get(otherRequest)).status()).toBe(404);
    const session: Schema['Session'] = await (await b.request.get(portal + '/api/session')).json();
    expect(Object.keys(session).sort()).toEqual(['authenticated', 'csrf_token', 'expires_at', ...(process.env.CAX_TEST_VERIFICATION==='1'?['verification_available']:[])]);
    if(process.env.CAX_TEST_VERIFICATION==='1')expect(session.verification_available).toBe(true);
    expect((await b.request.delete(otherRequest, { headers: { Origin: portal, 'X-CSRF-Token': session.csrf_token } })).status()).toBe(404);
    const cancelled = await submit(b, 'health');
    await activate(b.getByRole('button', { name: 'Cancel request for Health Coverage Demo' }));
    await expect(b.getByText('Request cancelled', { exact: true })).toBeVisible();
    const replacement = await submit(b, 'health');
    expect(replacement.id).not.toBe(cancelled.id);
    await activate(b.getByRole('button', { name: 'Cancel request for Health Coverage Demo' }));
    await expect(b.getByText('Request cancelled', { exact: true })).toBeVisible();
    await approve(a,'agency-a','retirement',created.id,'e2e');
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
    const cancel = page.waitForResponse(response => matches(response, '/api/v2/services/' + service + '/requests/' + pending.id, 'DELETE'));
    await activate(page.getByRole('button', { name: 'Cancel request for ' + names[service] }));
    expect((await cancel).status()).toBe(200);
    await expect(page.getByText('Request cancelled', { exact: true })).toBeVisible();
    await activate(page.getByRole('button', { name: 'Request access to ' + names[service] }));
    const resubmitted = page.waitForResponse(response => matches(response, '/api/services/' + service + '/requests', 'POST'));
    await activate(page.getByRole('button', { name: 'Confirm request access' }));
    const request: Schema['AccessRequest'] = await (await resubmitted).json();
    await approve(page,agency,service,request.id,'college-e2e');
    await refresh(page);
    const agencyURL = new URL(portal); agencyURL.hostname = agency + '.localhost'; agencyURL.port = String(Number(new URL(portal).port) + (agency === 'agency-c' ? 4 : 5));
    await launch(page, service, agencyURL.origin);
    await page.goto(portal + '/my-services');
    await connect(page, ['fafsa', 'irs-tax']);
    await operator(agency, 'grant', ['--person', 'person-a', '--state', 'revoked', '--operator', 'college-e2e']);
    await refresh(page);
    await expect(page.getByRole('button', { name: 'Open ' + names[service] })).toHaveCount(0);
  }
  // A reload restores session ownership without renewing consent. Removing the
  // college owner still preserves the independently connected health service.
  await page.goto(portal + '/my-services');
  await expect(page.getByRole('button',{name:'Sign out'})).toBeVisible();
  await expect(college.getByRole('checkbox',{name:'Recommend FAFSA Application Demo'})).toBeChecked();
  await expect(college.getByRole('checkbox',{name:'Recommend IRS Tax Records Demo'})).toBeChecked();
  await expect(page.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toBeVisible();
  await activate(college.getByRole('button', { name: 'Deactivate bundle' }));
  await expect(page.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Disconnect IRS Tax Records Demo' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Disconnect Health Coverage Demo' })).toBeVisible();
  await axe(page);
  await activate(page.getByRole('button', { name: 'Sign out' }));
  await expect(page.getByRole('link', { name: signInLabel })).toBeVisible();
});

test('synthetic lifecycle: information response, approval and rediscovery', async ({browser}) => {
 const context=await browser.newContext(); const citizen=await context.newPage(); const reviewer=await context.newPage();
 try {
  await signin(citizen,'A'); await connect(citizen,['retirement']); const request=await submit(citizen,'retirement');
  await reviewerPage(reviewer,'agency-a'); const row=reviewer.locator('li').filter({hasText:request.id});
  await tabActivate(reviewer,row.getByRole('button',{name:'Request information'})); await expect(row).toContainText('Information required');
  await activate(citizen.getByRole('button',{name:'Check request for Retirement Services Demo'}));
  await expect(citizen.getByText('Request information required',{exact:true})).toBeVisible();
  const handoff=citizen.waitForResponse(r=>matches(r,'/api/v2/services/retirement/requests/'+request.id+'/information','POST'));
  await activate(citizen.getByRole('button',{name:'Respond at Retirement Services Demo'})); const started=await handoff;
  expect(started.status()).toBe(200); expect(started.request().postDataJSON()).toEqual({confirmed:true,expected_version:2});
  await expect(citizen).toHaveURL(retirementAgency+'/information'); await axe(citizen); await axe(reviewer);
  await citizen.evaluate(()=>window.dispatchEvent(new PageTransitionEvent('pagehide',{persisted:true})));
  await expect(citizen.getByLabel('Yes')).toHaveCount(0); await expect(citizen.locator('main')).toHaveText('Checking your session when you return.');
  const restored=citizen.waitForNavigation(); await citizen.evaluate(()=>window.dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true}))); await restored; await expect(citizen.getByLabel('Yes')).toBeVisible();
  await citizen.setViewportSize({width:390,height:844}); await axe(citizen);
  await tabActivate(citizen,citizen.getByRole('button',{name:'Submit response'}));
  expect(await citizen.getByLabel('Yes').evaluate((el:HTMLInputElement)=>el.validity.valueMissing)).toBe(true);
  for(let i=0;i<20 && !(await citizen.getByLabel('Yes').evaluate(el=>el===document.activeElement));i++)await citizen.keyboard.press('Tab');
  await expect(citizen.getByLabel('Yes')).toBeFocused(); await citizen.keyboard.press('Space'); await expect(citizen.getByLabel('Yes')).toBeChecked(); const submitted = citizen.waitForResponse(r=>new URL(r.url()).pathname==='/information' && r.request().method()==='POST'); await tabActivate(citizen,citizen.getByRole('button',{name:'Submit response'}));
  const response = await submitted; const metadata = await response.request().allHeaders(); expect(metadata['origin']).toBe('null'); expect(metadata['sec-fetch-site']).toBe('same-origin'); expect(metadata['sec-fetch-mode']).toBe('navigate'); expect(metadata['sec-fetch-dest']).toBe('document'); expect(response.status()).toBe(200);
  await expect(citizen.getByRole('heading',{name:'Response received'})).toBeVisible(); await axe(citizen);
  await citizen.goBack(); await expect(citizen.getByLabel('Yes')).toHaveCount(0);
  await reviewer.goto(retirementAgency+'/healthz'); await reviewer.goBack(); await expect(reviewer.getByRole('heading',{name:'Requests'})).toBeVisible();
  await reviewer.reload(); const refreshed=reviewer.locator('li').filter({hasText:request.id}); await expect(refreshed).toContainText('pending');
  await activate(refreshed.getByRole('button',{name:'View information for '+request.id})); await expect(refreshed.getByText('Answer: Yes')).toBeVisible(); await expect(refreshed.getByText('Prompt version: 1')).toBeVisible(); await expect(refreshed.getByText('Request version: 3')).toBeVisible();
  await tabActivate(reviewer,refreshed.getByRole('button',{name:'approve'})); await expect(refreshed).toContainText('approved'); await expect(reviewer.locator('main > [role=status]')).toContainText('Decision recorded');
  await activate(reviewer.getByRole('button',{name:'Load grants and reviews'})); await axe(reviewer);
  await reviewer.setViewportSize({width:390,height:844}); await axe(reviewer);
  await reviewer.evaluate(()=>{document.body.style.zoom='2'});
  expect(await reviewer.evaluate(()=>document.documentElement.scrollWidth<=document.documentElement.clientWidth)).toBe(true);
  await reviewer.evaluate(()=>{document.body.style.zoom=''});
  await citizen.goto(portal+'/my-services'); await connect(citizen,['retirement']); await activate(citizen.getByRole('button',{name:'Check request for Retirement Services Demo'})); await expect(citizen.getByText('Request approved',{exact:true})).toBeVisible();
  await activate(citizen.getByRole('button',{name:'Sign out'})); await signin(citizen,'A'); await connect(citizen,['retirement']); await expect(citizen.getByRole('button',{name:'Open Retirement Services Demo'})).toBeVisible(); await launch(citizen,'retirement',retirementAgency);
  const grants=reviewer.getByRole('region',{name:'Grants and access reviews'}); await activate(grants.getByRole('button',{name:'suspend'}).first());
  await expect(grants.getByRole('status')).toContainText('Grant decision recorded');
 } finally { await context.close(); }
});

test('synthetic lifecycle: denial and information cancellation block late responses', async ({browser}) => {
 const context=await browser.newContext(); const citizen=await context.newPage(); const reviewer=await context.newPage();
 try {
  await signin(citizen,'A'); await connect(citizen,['fafsa','irs-tax']);
  const denied=await submit(citizen,'fafsa'); await reviewerPage(reviewer,'agency-c');
  const denialRow=reviewer.locator('li').filter({hasText:denied.id}); await tabActivate(reviewer,denialRow.getByRole('button',{name:'deny'})); await expect(denialRow).toContainText('denied'); await expect(reviewer.locator('main > [role=status]')).toContainText('Decision recorded'); await axe(reviewer);
  await activate(citizen.getByRole('button',{name:'Check request for FAFSA Application Demo'})); await expect(citizen.getByText('Request denied',{exact:true})).toBeVisible();
  await reviewer.getByRole('button',{name:'Sign out'}).click(); await reviewerPage(reviewer,'agency-d');
  const request=await submit(citizen,'irs-tax'); await reviewer.reload(); const infoRow=reviewer.locator('li').filter({hasText:request.id}); await activate(infoRow.getByRole('button',{name:'Request information'})); await expect(infoRow).toContainText('Information required');
  await activate(citizen.getByRole('button',{name:'Check request for IRS Tax Records Demo'})); await activate(citizen.getByRole('button',{name:'Respond at IRS Tax Records Demo'}));
  const irsAgency=new URL(portal); irsAgency.hostname='agency-d.localhost'; irsAgency.port=String(Number(irsAgency.port)+5); await expect(citizen).toHaveURL(irsAgency.origin+'/information');
  const portalTab=await context.newPage(); await portalTab.goto(portal+'/my-services'); await connect(portalTab,['irs-tax']);
  await activate(portalTab.getByRole('button',{name:'Check request for IRS Tax Records Demo'})); await activate(portalTab.getByRole('button',{name:'Cancel request for IRS Tax Records Demo'})); await expect(portalTab.getByText('Request cancelled',{exact:true})).toBeVisible();
  await citizen.getByLabel('Yes').check(); const late=citizen.waitForResponse(r=>new URL(r.url()).pathname==='/information' && r.request().method()==='POST'); await activate(citizen.getByRole('button',{name:'Submit response'})); expect((await late).status()).toBe(409);
 } finally { await context.close(); }
});

test('all five bundle reviews edit before consent and isolate overlapping connections', async ({page}) => {
 await signin(page,'B');
 const catalogResponse=await page.request.get(portal+'/api/catalog'); const catalog:Schema['Catalog']=await catalogResponse.json();
 expect(catalog.bundles).toHaveLength(5);
 let privateCalls=0; let transactionCalls=0;
 page.on('request',r=>{const u=new URL(r.url());if(u.origin===portal && u.pathname==='/api/my-services')privateCalls++;if(u.origin===portal && /\/requests|\/launch$/.test(u.pathname) && r.method()==='POST')transactionCalls++;});
 for(const bundle of catalog.bundles){
  const review=page.getByRole('article',{name:bundle.name});
  const chosen=bundle.service_ids[0] as Service;
  for(const id of bundle.service_ids)await review.getByRole('checkbox',{name:'Recommend '+names[id as Service]}).check();
  for(const id of bundle.service_ids.slice(1))await review.getByRole('checkbox',{name:'Recommend '+names[id as Service]}).uncheck();
  await expect(review.getByText('Selected: 1 of '+bundle.service_ids.length)).toBeVisible();
  await expect(review.getByText(/Requested operation: status check/)).toHaveCount(bundle.service_ids.length);
  await expect(review.getByText(/Duration: this session only/)).toHaveCount(bundle.service_ids.length);
  await expect(review.getByText(/Data boundary: agency-owned/)).toHaveCount(bundle.service_ids.length);
  const before=privateCalls; await activate(review.getByRole('button',{name:'Use selected recommendations'}));expect(privateCalls).toBe(before);
  const consent=page.waitForResponse(r=>matches(r,'/api/consents','POST'));const dashboard=page.waitForResponse(r=>matches(r,'/api/my-services'));
  await activate(page.getByRole('button',{name:'Allow selected status checks'}));
  const permission=await consent;expect(permission.status()).toBe(200);expect(permission.request().postDataJSON()).toEqual({service_ids:[chosen],purpose:'status'});
  const result:Schema['Dashboard']=await(await dashboard).json();expect(result.statuses.map(s=>s.service_id)).toEqual([chosen]);
  await expect(page.getByRole('button',{name:'Disconnect '+names[chosen]})).toHaveCount(1);expect(privateCalls).toBe(before+1);
  const withdrawal=page.waitForResponse(r=>matches(r,'/api/selections','PUT'));
  await activate(review.getByRole('button',{name:'Deactivate bundle'}));expect((await withdrawal).status()).toBe(200);
  await expect(page.getByRole('button',{name:'Disconnect '+names[chosen]})).toHaveCount(0);
 }
 const shared=catalog.services.find(s=>catalog.bundles.filter(b=>b.service_ids.includes(s.id)).length>1)!;
 const owners=catalog.bundles.filter(b=>b.service_ids.includes(shared.id)).slice(0,2);
 for(const owner of owners){const review=page.getByRole('article',{name:owner.name});await review.getByRole('checkbox',{name:'Recommend '+shared.name}).check();await activate(review.getByRole('button',{name:'Use selected recommendations'}));}
 await expect(page.getByRole('button',{name:'Allow selected status checks'})).toBeEnabled();
 const before=privateCalls;await activate(page.getByRole('button',{name:'Allow selected status checks'}));await expect(page.getByRole('button',{name:'Disconnect '+shared.name})).toHaveCount(1);expect(privateCalls).toBe(before+1);
 await page.reload();await expect(page.getByRole('button',{name:'Disconnect '+shared.name})).toHaveCount(1);
 await activate(page.getByRole('article',{name:owners[0].name}).getByRole('button',{name:'Deactivate bundle'}));await expect(page.getByRole('button',{name:'Disconnect '+shared.name})).toHaveCount(1);
 await activate(page.getByRole('article',{name:owners[1].name}).getByRole('button',{name:'Deactivate bundle'}));await expect(page.getByRole('button',{name:'Disconnect '+shared.name})).toHaveCount(0);
 expect(transactionCalls).toBe(0);
 await activate(page.getByRole('button',{name:'Sign out'}));await expect(page.getByRole('link',{name:signInLabel})).toBeVisible();await page.goBack();await expect(page.getByRole('button',{name:/Disconnect /})).toHaveCount(0);
});

test('native retry generation survives two lost portal responses and a reload',async({page})=>{
 await signin(page,'B');await connect(page,['health']);
 const refs:string[]=[];const keys:string[]=[];const generations:string[]=[];let completed=0;
 await page.route(portal+'/api/services/health/requests',async route=>{
  const response=await route.fetch();if(response.status()!==200)throw new Error('Synthetic retry operation failed.');
  const result:Schema['AccessRequest']=await response.json();refs.push(result.id);const headers=route.request().headers();keys.push(headers['idempotency-key']);generations.push(headers['x-cax-operation-intent']+':'+headers['x-cax-operation-generation']);completed++;
  if(completed<=2)await route.abort('failed');else await route.fulfill({response});
 });
 await activate(page.getByRole('button',{name:'Request access to Health Coverage Demo'}));await activate(page.getByRole('button',{name:'Confirm request access'}));
 await expect(page.getByRole('button',{name:'Retry same request for Health Coverage Demo'})).toBeVisible();
 // Make the original request terminal while its successful response is still lost.
 const session:Schema['Session']=await (await page.request.get(portal+'/api/session')).json();
 const current:Schema['AccessRequestV2']=await (await page.request.get(portal+'/api/v2/services/health/requests/'+refs[0])).json();
 const cancelPath=portal+'/api/v2/services/health/requests/'+refs[0];
 const rejectedKey=crypto.randomUUID();
 const conflict=await page.request.delete(cancelPath,{headers:{'X-CSRF-Token':session.csrf_token,'Idempotency-Key':rejectedKey,'X-CAX-Operation-Intent':'new','X-CAX-Operation-Generation':'0'},data:{expected_version:current.version+1}});
 expect(conflict.status()).toBe(409);
 const retryConflict=await page.request.delete(cancelPath,{headers:{'X-CSRF-Token':session.csrf_token,'Idempotency-Key':crypto.randomUUID(),'X-CAX-Operation-Intent':'retry','X-CAX-Operation-Generation':'1'},data:{expected_version:current.version}});
 expect(retryConflict.status()).toBe(409);
 const cancelled=await page.request.delete(cancelPath,{headers:{'X-CSRF-Token':session.csrf_token,'Idempotency-Key':crypto.randomUUID(),'X-CAX-Operation-Intent':'new','X-CAX-Operation-Generation':'1'},data:{expected_version:current.version}});
 expect(cancelled.status()).toBe(200);expect((await cancelled.json()).state).toBe('cancelled');
 await page.reload();await expect(page.getByRole('button',{name:'Sign out'})).toBeVisible();
 await activate(page.getByRole('button',{name:'Retry same request for Health Coverage Demo'}));await expect.poll(()=>completed).toBe(2);
 await activate(page.getByRole('button',{name:'Retry same request for Health Coverage Demo'}));await expect(page.getByText('Request cancelled',{exact:true})).toBeVisible();
 expect(refs).toHaveLength(3);expect(new Set(refs).size).toBe(1);expect(keys[1]).not.toBe(keys[0]);expect(keys[2]).toBe(keys[1]);expect(generations).toEqual(['new:0','retry:1','retry:1']);
 await activate(page.getByRole('button',{name:'Sign out'}));
});

test('withdrawal prevents an agency response from returning through browser history', async ({browser}) => {
 const context=await browser.newContext(); const citizen=await context.newPage(); const reviewer=await context.newPage();
 try {
  await signin(citizen,'A'); await connect(citizen,['retirement']); const request=await submit(citizen,'retirement');
  await reviewerPage(reviewer,'agency-a'); const row=reviewer.locator('li').filter({hasText:request.id});
  await activate(row.getByRole('button',{name:'Request information'}));
  await activate(citizen.getByRole('button',{name:'Check request for Retirement Services Demo'}));
  await activate(citizen.getByRole('button',{name:'Respond at Retirement Services Demo'}));
  await expect(citizen.getByLabel('Yes')).toBeVisible(); await citizen.goto(retirementAgency+'/healthz');
  const portalTab=await context.newPage(); await portalTab.goto(portal+'/my-services');
  const historyTab=await context.newPage(); await historyTab.goto(portal+'/my-services');
  await expect(historyTab.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();
  await historyTab.goto(retirementAgency+'/healthz');
  await activate(portalTab.getByRole('button',{name:'Disconnect Retirement Services Demo'}));
  await expect(portalTab.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toHaveCount(0);
  await citizen.goBack(); await expect(citizen.getByLabel('Yes')).toHaveCount(0);
  await historyTab.goBack(); await expect(historyTab.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toHaveCount(0);
  await expect(historyTab.getByText('Request information required',{exact:true})).toHaveCount(0);
  const reviewTab=await context.newPage(); await reviewTab.goto(reviewer.url()); await expect(reviewTab.getByRole('button',{name:'Sign out'})).toBeVisible();
  await reviewer.goto(retirementAgency+'/healthz'); await activate(reviewTab.getByRole('button',{name:'Sign out'}));
  await reviewer.goBack(); await expect(reviewer.getByRole('button',{name:'Sign in'})).toBeVisible(); await expect(reviewer.getByText(request.id)).toHaveCount(0);
  await connect(portalTab,['retirement']); await activate(portalTab.getByRole('button',{name:'Check request for Retirement Services Demo'}));
  await activate(portalTab.getByRole('button',{name:'Respond at Retirement Services Demo'})); await expect(portalTab.getByLabel('Yes')).toBeVisible();
  await portalTab.goto(retirementAgency+'/healthz'); const logoutTab=await context.newPage(); await logoutTab.goto(portal+'/my-services');
  await activate(logoutTab.getByRole('button',{name:'Sign out'})); await portalTab.goBack(); await expect(portalTab.getByLabel('Yes')).toHaveCount(0);
 } finally {await context.close()}
});
