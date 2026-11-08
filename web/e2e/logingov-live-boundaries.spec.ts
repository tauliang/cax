import { randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
import { readFile, writeFile } from 'node:fs/promises';
import { promisify } from 'node:util';
import { join } from 'node:path';
import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import { deliveryAcknowledgements, liveSubscriptions, readAgency, readSubscriptions, replayRetiredEvent, type Subscription } from './logingov-boundary-data';

import { reviewerControl } from './reviewer-denials';

const execute = promisify(execFile);
const portal = process.env.CAX_FULLSTACK_URL ?? 'http://cax.localhost:18080';
const root = process.env.CAX_LIVE_BOUNDARY_ROOT;
const mode = process.env.CAX_LIVE_BOUNDARY_MODE;
test.skip(!root || (mode !== 'real' && mode !== 'fixture'), 'Requires an explicitly owned local acceptance stack.');

test.beforeEach(async ({ page }) => {
  const origin = new URL(portal);
  if (origin.protocol !== 'http:' || origin.hostname !== 'cax.localhost' || !origin.port || origin.origin !== portal) {
    throw new Error('Use an owned local CAX sandbox origin.');
  }
  if (mode === 'fixture') {
    await page.context().route(url => url.hostname !== '127.0.0.1' && !url.hostname.endsWith('.localhost'),
      route => route.abort());
  }
});

const services = { A: ['retirement', 'Retirement Services Demo'], B: ['health', 'Health Coverage Demo'] } as const;

async function signIn(page: Page) {
  await page.goto(portal + '/');
  if (mode === 'fixture') {
    await page.getByRole('link', { name: 'Sign in with Login.gov sandbox' }).click();
    await page.getByRole('button', { name: 'Sign in as Person A' }).click();
  } else {
    console.log('CAX_BOUNDARY_BROWSER_READY');
  }
  try {
    await page.waitForURL(url => url.origin === portal && url.pathname === '/my-services', { timeout: 480_000 });
    await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible();
  } catch {
    throw new Error('No authenticated return to local My Services was observed.');
  }
}

async function sessionHeaders(page: Page) {
  const response = await page.request.get(portal + '/api/session');
  const session = await response.json();
  if (session.authenticated !== true || typeof session.csrf_token !== 'string' || !session.csrf_token) {
    throw new Error('The boundary probe needs a current citizen session.');
  }
  return { Origin: portal, 'X-CSRF-Token': session.csrf_token };
}

async function consent(page: Page, agencies: Array<keyof typeof services>) {
  for (const key of agencies) {
    await page.getByRole('checkbox', { name: 'Select ' + services[key][1], exact: true }).check();
  }
  await page.getByRole('button', { name: 'Allow selected status checks' }).click();
  for (const key of agencies) {
    await expect(page.getByRole('button', { name: 'Disconnect ' + services[key][1], exact: true })).toBeVisible();
  }
}

test('citizen subscription and agency boundaries', async ({ page, request }) => {
  const expiry = process.env.CAX_LIVE_BOUNDARY_EXPIRY === '1';
  test.setTimeout(expiry ? 2_400_000 : 600_000);
  let idme = 0;
  page.context().on('request', r => {
    const host = new URL(r.url()).hostname;
    if (/^(?:.*\.)?(?:id\.me|idmelabs\.com)$/.test(host)) idme++;
  });
  const startA = liveSubscriptions(await readSubscriptions('A')).length;
  const startB = liveSubscriptions(await readSubscriptions('B')).length;
  expect(startA + startB).toBe(0);
  await signIn(page);
  const headers = await sessionHeaders(page);
  expect(liveSubscriptions(await readSubscriptions('A')).length + liveSubscriptions(await readSubscriptions('B')).length).toBe(0);

  const canary = 'provider-canary-' + randomUUID();
  const forged = await page.request.post(portal + '/api/consents', {
    headers, data: { service_ids: ['retirement', 'health'], purpose: 'status', sub: canary, subject: canary },
  });
  expect(forged.status()).toBe(400);
  expect((await forged.text()).includes(canary)).toBe(false);
  expect(liveSubscriptions(await readSubscriptions('A')).length + liveSubscriptions(await readSubscriptions('B')).length).toBe(0);

  await consent(page, ['A', 'B']);
  const [listA, listB] = await Promise.all([readSubscriptions('A'), readSubscriptions('B')]);
  const [a] = liveSubscriptions(listA);
  const [b] = liveSubscriptions(listB);
  expect(liveSubscriptions(listA).length).toBe(1);
  expect(liveSubscriptions(listB).length).toBe(1);
  for (const field of ['handle', 'account_id', 'session_id', 'consent_id', 'subject'] as const) {
    expect(Boolean(a[field]) && Boolean(b[field]) && a[field] !== b[field], 'Separate agencies must get distinct scoped references.').toBe(true);
  }
  console.log('CAX_SUBSCRIPTION_SCOPE');

  await runPrivacyAndOutage(page, request, headers, [a, b], canary, () => expect(idme).toBe(0));
  await runRetirement(page, headers, a.handle, b.handle);
  expect(idme).toBe(0);
  if (expiry) await runExpiry(page);
});

const retirementConnection = 'Disconnect Retirement Services Demo';
const retirementRequest = 'Cancel request for Retirement Services Demo';

async function expectEmptyDashboard(page: Page) {
  await expect(page.getByRole('button', { name: retirementConnection, exact: true })).toHaveCount(0);
  await expect(page.getByRole('button', { name: retirementRequest, exact: true })).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: 'Select Retirement Services Demo', exact: true })).not.toBeChecked();
}

async function expectSignedOutHistory(page: Page) {
  await expect(page.getByRole('link', { name: 'Sign in with Login.gov sandbox' })).toBeVisible();
  await expectEmptyDashboard(page);
  expect((await page.request.get(portal + '/api/my-services')).status()).toBe(401);
  return page.evaluate(() => document.documentElement.dataset.historyRestored === 'true');
}

async function failedReplacement(page: Page) {
  try {
    // Follow only the CAX and gateway hops here. The correlated provider error
    // is synthetic and never sent to the real Login.gov issuer.
    const start = await page.request.get(portal + '/auth/login', { maxRedirects: 0 });
    const gateway = new URL(start.headers().location);
    if (gateway.hostname !== 'gateway.localhost' || gateway.pathname !== '/auth/start') throw new Error();
    const authorization = await page.request.get(gateway.toString(), { maxRedirects: 0 });
    const request = new URL(authorization.headers().location);
    const state = request.searchParams.get('state');
    const callback = new URL(request.searchParams.get('redirect_uri') ?? '');
    if (!state || callback.origin !== gateway.origin || callback.pathname !== '/auth/logingov/callback') throw new Error();
    callback.searchParams.set('state', state);
    callback.searchParams.set('error', 'server_error');
    callback.searchParams.set('error_description', 'synthetic-private-provider-error');
    await page.goto(callback.toString());
  } catch {
    throw new Error('The correlated callback-failure probe could not complete.');
  }
}

for (const outcome of ['cancel', 'error', 'idle'] as const) {
  test(`private dashboard history after ${outcome}`, async ({ page }) => {
    test.setTimeout(outcome === 'idle' ? 2_400_000 : 1_100_000);
    await page.addInitScript(() => {
      window.addEventListener('pageshow', event => {
        if (event.persisted) document.documentElement.dataset.historyRestored = 'true';
      });
    });
    if (outcome === 'idle' && mode === 'fixture') await page.clock.install();
    await signIn(page);
    const headers = await sessionHeaders(page);
    await consent(page, ['A']);
    const prior = await createRequest(page, 'A', []);
    await expect(page.getByRole('button', { name: retirementRequest, exact: true })).toBeVisible();
    let mutations = 0;
    page.on('request', request => {
      const url = new URL(request.url());
      if (url.origin === portal && /\/api\/(?:v2\/)?services\/retirement\/requests(?:\/|$)/.test(url.pathname) && request.method() !== 'GET') mutations++;
    });
    if (outcome === 'cancel') {
      await page.goto(portal + '/auth/login');
      if (mode === 'real') await page.getByRole('link', { name: /Back to Citizen Access Exchange/ }).click();
      else await page.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(page.getByRole('alert').filter({ hasText: 'Sign-in was cancelled.' })).toBeVisible();
    } else if (outcome === 'error') {
      await failedReplacement(page);
      await expect(page.getByRole('alert').filter({ hasText: 'Sign-in could not be completed.' })).toBeVisible();
      await expect(page.getByText('synthetic-private-provider-error')).toHaveCount(0);
    } else {
      console.log('CAX_HISTORY_IDLE_WAIT');
      if (mode === 'fixture') await page.clock.fastForward(16 * 60_000);
      else await new Promise(resolve => setTimeout(resolve, 15 * 60_000 + 2_000));
      await expect(page.getByRole('alert').filter({ hasText: 'Your session ended.' })).toBeVisible();
      await expectEmptyDashboard(page);
      // The fixture clock advances only the browser. Retire its real server
      // session before checking restored pages, without claiming wall-clock expiry.
      if (mode === 'fixture') expect((await page.request.post(portal + '/api/logout', { headers })).status()).toBe(204);
      await page.goto(portal + '/#explore');
    }
    await expectSignedOutHistory(page);
    await page.goBack({ waitUntil: 'commit' });
    if (new URL(page.url()).origin !== portal) await page.goBack({ waitUntil: 'commit' });
    await expect(page).toHaveURL(portal + '/my-services');
    const backRestored = await expectSignedOutHistory(page);
    await page.goForward({ waitUntil: 'commit' });
    if (new URL(page.url()).origin !== portal) await page.goForward({ waitUntil: 'commit' });
    const forwardRestored = await expectSignedOutHistory(page);
    console.log(backRestored || forwardRestored ? 'CAX_HISTORY_PERSISTED' : 'CAX_HISTORY_NAVIGATION');
    await signIn(page);
    await expectEmptyDashboard(page);
    await consent(page, ['A']);
    await expect(page.getByRole('button', { name: retirementRequest, exact: true })).toBeVisible();
    const status = await (await page.request.get(portal + '/api/my-services')).json();
    expect(status.statuses.some((row: { request_ref?: string }) => row.request_ref === prior)).toBe(true);
    expect(mutations).toBe(0);
    console.log('CAX_HISTORY_VERIFIED');
  });
}

test('old agency event leaves the new session intact', async ({ page, request, browser }) => {
  test.setTimeout(950_000);
  const acknowledgements = () => deliveryAcknowledgements(root!, portal);
  const decisions = () => readAgency<number>('A', 'SELECT count(*) FROM decisions');
  const status = async (uncached = false) => {
    const response = await page.request.get(portal + '/api/my-services', {
      headers: uncached ? { 'Cache-Control': 'no-cache' } : undefined,
    });
    expect(response.status()).toBe(200);
    const state = (await response.json()).statuses.find((row: { service_id: string }) => row.service_id === 'retirement');
    if (!state) throw new Error('The connected retirement service was missing.');
    return state as { state: string; valid_until: string; request_ref?: string; decision_ref: string };
  };

  await signIn(page);
  await consent(page, ['A']);
  const [old] = liveSubscriptions(await readSubscriptions('A'));
  if (!old) throw new Error('The first agency subscription was missing.');
  const baseline = await acknowledgements();
  await agencyControl('A', 'hold');
  let held = true;
  try {
    const owned = await createRequest(page, 'A', []);
    const queued = await readEvents('A');
    expect(queued.length).toBe(1);
    const [event] = queued;
    expect(event.subscription_handle === old.handle && event.consent_generation === old.generation).toBe(true);
    await page.getByRole('button', { name: 'Sign out', exact: true }).click();
    await expect(page.getByRole('link', { name: 'Sign in with Login.gov sandbox' })).toBeVisible();
    expect((await page.request.get(portal + '/api/my-services')).status()).toBe(401);
    expect((await readSubscriptions('A')).some(row => row.handle === old.handle && row.retired)).toBe(true);
    expect((await readEvents('A')).length).toBe(0);

    await signIn(page);
    await expectEmptyDashboard(page);
    await consent(page, ['A']);
    const [current] = liveSubscriptions(await readSubscriptions('A'));
    if (!current) throw new Error('The replacement agency subscription was missing.');
    expect(current.account_id === old.account_id && current.handle !== old.handle && current.session_id !== old.session_id && current.consent_id !== old.consent_id).toBe(true);
    const warm = await status(true);
    expect(warm.state === 'pending' && warm.request_ref === owned).toBe(true);
    const countBefore = await decisions();
    expect(await acknowledgements()).toBe(baseline);
    await agencyControl('A', 'restore');
    held = false;
    // Retirement purges unsent events. Replay the retained payload with the
    // owning agency's keys to exercise a delivery that was already in flight.
    await replayRetiredEvent(root!, event);
    expect(Date.now() < Date.parse(String(event.expires_at)) && Date.now() < Date.parse(warm.valid_until)).toBe(true);
    expect(await acknowledgements()).toBe(baseline);
    const after = await status();
    expect(after.state === warm.state && after.decision_ref === warm.decision_ref && after.request_ref === owned).toBe(true);
    expect(await decisions()).toBe(countBefore);
    await expect(page.getByRole('button', { name: retirementConnection, exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: retirementRequest, exact: true })).toBeVisible();

    const isolated = await browser.newContext();
    try {
      await isolated.addCookies([{ name: 'cax_session', value: old.handle, url: portal, httpOnly: true }]);
      expect((await isolated.request.get(portal + '/api/my-services')).status()).toBe(401);
    } finally {
      await isolated.close();
    }

    const reviewerOrigin = `http://review-agency-a.localhost:${Number(new URL(portal).port) + 20}`;
    const reviewer = await reviewerControl(request, reviewerOrigin, join(root!, 'keys/agency-a/reviewer.json'), owned);
    const positiveWarm = await status(true);
    expect(positiveWarm.state).toBe('pending');
    const beforeApproval = await decisions();
    expect(await reviewer.approve()).toBe(200);
    await expect.poll(acknowledgements).toBeGreaterThan(baseline);
    expect((await status()).state).toBe('active');
    expect(Date.now() < Date.parse(positiveWarm.valid_until)).toBe(true);
    expect(await decisions()).toBeGreaterThan(beforeApproval);
    console.log('CAX_LATE_EVENT_VERIFIED');
  } finally {
    if (held) await agencyControl('A', 'restore');
  }
});

async function agencyControl(agency: 'A' | 'B', action: 'hold' | 'restore') {
  try {
    await execute(join(root!, 'democtl'), ['--agency', 'agency-' + agency.toLowerCase(), 'scenario',
      'apply', '--name', 'events@1', '--action', action], { timeout: 8_000 });
  } catch {
    throw new Error('The owned agency delivery control failed.');
  }
}

async function createRequest(page: Page, agency: 'A' | 'B', markers: string[]) {
  const [id, name] = services[agency];
  await page.getByRole('button', { name: 'Request access to ' + name, exact: true }).click();
  const created = page.waitForResponse(r => r.url() === portal + '/api/services/' + id + '/requests' && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Confirm request access' }).click();
  const response = await created;
  expect(response.status()).toBe(200);
  const text = await response.text();
  inspectPayload(text, markers);
  const body = JSON.parse(text);
  if (body.state !== 'pending' || typeof body.id !== 'string') throw new Error('No pending simulated request was created.');
  return body.id as string;
}

const privateField = /"(?:id_token|access_token|client_assertion|private_key|subject|sub|profile|email|auth_time|session_id|consent_id|raw_case_data)"\s*:/i;
const providerValue = /\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|-----BEGIN (?:RSA |EC )?PRIVATE KEY-----/i;

function inspectPayload(text: string, markers: string[], allowAccountID = false) {
  const illegal = privateField.test(text) || providerValue.test(text)
    || (!allowAccountID && /"account_id"\s*:/.test(text))
    || markers.some(marker => Boolean(marker) && text.includes(marker));
  expect(illegal, 'A scoped privacy scan found a protected value or field.').toBe(false);
}

async function readEvents(agency: 'A' | 'B') {
  return readAgency<Record<string, unknown>[]>(agency, "SELECT COALESCE(json_agg(payload),'[]'::json) FROM event_outbox WHERE state='pending'");
}

async function runPrivacyAndOutage(
  page: Page, reviewers: APIRequestContext, headers: Record<string, string>, pair: Subscription[], canary: string, proveNoIDME: () => void,
) {
  const privateRefs = pair.flatMap(s => [s.subject, s.handle, s.account_id, s.session_id, s.consent_id]);
  const held: Array<'A' | 'B'> = [];
  let retirement: Awaited<ReturnType<typeof reviewerControl>> | undefined;
  try {
    for (const agency of ['A', 'B'] as const) {
      await agencyControl(agency, 'hold');
      held.push(agency);
      const id = await createRequest(page, agency, [...privateRefs, canary]);
      const suffix = agency.toLowerCase();
      const reviewer = new URL(portal);
      reviewer.hostname = 'review-agency-' + suffix + '.localhost';
      reviewer.port = String(Number(reviewer.port) + (agency === 'A' ? 20 : 21));
      const control = await reviewerControl(reviewers, reviewer.origin, join(root!, 'keys', 'agency-' + suffix, 'reviewer.json'), id);
      const owning = pair[agency === 'A' ? 0 : 1];
      expect(control.accountID === owning.account_id, 'The owning reviewer queue must use its agency account reference.').toBe(true);
      for (const body of await control.payloads()) {
        inspectPayload(body, [...privateRefs.filter(value => value !== owning.account_id), canary], true);
      }
      if (agency === 'A') retirement = control;
    }
    for (const path of ['/api/session', '/api/selections', '/api/my-services']) {
      const result = await page.request.get(portal + path);
      expect(result.status()).toBe(200);
      inspectPayload(await result.text(), [...privateRefs, canary]);
    }
    const state = await page.context().cookies(portal);
    const browserStorage = await page.evaluate(() => ({ local: { ...localStorage }, session: { ...sessionStorage } }));
    inspectPayload(JSON.stringify([state, browserStorage]), [...privateRefs, canary]);
    console.log('CAX_REVIEWER_PRIVACY');

    const keys = ['aggregate_version', 'audience', 'consent_generation', 'expires_at', 'id', 'issuer',
      'occurred_at', 'service_id', 'subscription_handle', 'type', 'version'];
    for (const [i, agency] of (['A', 'B'] as const).entries()) {
      const events = await readEvents(agency);
      expect(events.length).toBeGreaterThan(0);
      for (const event of events) {
        expect(Object.keys(event).sort()).toEqual(keys);
        expect(event.subscription_handle === pair[i].handle && event.service_id === services[agency][0]).toBe(true);
        inspectPayload(JSON.stringify(event), [...privateRefs.filter(value => value !== pair[i].handle), canary]);
      }
    }
    for (const service of ['cax', 'gateway', 'agency-a', 'agency-b', 'agency-c', 'agency-d']) {
      inspectPayload(await readFile(join(root!, service + '.log'), 'utf8'), [...privateRefs, canary]);
    }
    proveNoIDME();
    console.log('CAX_EVENT_PRIVACY');
  } finally {
    for (const agency of held.reverse()) await agencyControl(agency, 'restore');
  }
  if (!retirement) throw new Error('The retirement reviewer was not available.');
  await outageAndRevocation(page, headers, retirement);
}

async function runRetirement(page: Page, headers: Record<string, string>, a: string, b: string) {
  const anon = await page.context().browser()!.newContext();
  try {
    await anon.addCookies([{ name: 'cax_session', value: b, url: portal, httpOnly: true }]);
    expect((await anon.request.get(portal + '/api/my-services')).status()).toBe(401);
  } finally {
    await anon.close();
  }
  expect((await page.request.delete(portal + '/api/consents/retirement', { headers })).status()).toBe(204);
  expect((await readSubscriptions('A')).some(row => row.handle === a && row.retired)).toBe(true);
  expect(liveSubscriptions(await readSubscriptions('B')).some(row => row.handle === b)).toBe(true);
  expect((await page.request.post(portal + '/api/logout', { headers })).status()).toBe(204);
  expect((await readSubscriptions('B')).some(row => row.handle === b && row.retired)).toBe(true);
  expect((await page.request.get(portal + '/api/my-services')).status()).toBe(401);
  console.log('CAX_RETIREMENT_WITHDRAWAL_LOGOUT');
}

async function fault(action: 'pause' | 'resume') {
  await writeFile(join(root!, 'browser-control'), action, { flag: 'wx', mode: 0o600 });
  await expect.poll(async () => {
    try {
      return (await readFile(join(root!, 'browser-control-result'), 'utf8')) === action;
    } catch {
      return false;
    }
  }, { timeout: 5_000 }).toBe(true);
}

async function outageAndRevocation(
  page: Page, headers: Record<string, string>, reviewer: Awaited<ReturnType<typeof reviewerControl>>,
) {
  const statuses = async () => {
    const response = await page.request.get(portal + '/api/my-services', { headers: { 'Cache-Control': 'no-cache' } });
    expect(response.status()).toBe(200);
    const { statuses } = await response.json() as { statuses: { service_id: string; state: string; effect: string }[] };
    return { a: statuses.find(s => s.service_id === 'retirement'), b: statuses.find(s => s.service_id === 'health') };
  };
  expect(await reviewer.approve()).toBe(200);
  expect((await reviewer.snapshot()).grant).toBe('active');
  try {
    await fault('pause');
    const during = await statuses();
    expect(during.a?.state === 'unavailable' && during.a.effect === 'indeterminate').toBe(true);
    expect(Boolean(during.b) && during.b?.effect !== 'indeterminate').toBe(true);
    const gateway = new URL(portal);
    gateway.hostname = 'gateway.localhost';
    gateway.port = String(Number(gateway.port) + 1);
    expect((await page.request.get(gateway.origin + '/readyz')).status()).toBe(200);
  } finally {
    await fault('resume');
  }
  await expect.poll(async () => (await statuses()).a?.state, { timeout: 25_000, intervals: [2_000] }).toBe('active');

  await page.reload();
  await page.getByRole('button', { name: 'Open Retirement Services Demo', exact: true }).click({ timeout: 10_000 });
  await page.getByRole('button', { name: 'Confirm launch' }).click({ timeout: 10_000 });
  await expect(page.getByRole('heading', { name: 'Demonstration resource' })).toBeVisible();
  expect(await reviewer.revoke()).toBe(200);
  expect((await page.reload())?.status()).toBe(403);
  expect((await page.request.post(portal + '/api/services/retirement/launch', {
    headers, data: { confirmed: true, purpose: 'launch' },
  })).status()).toBe(403);
  console.log('CAX_AGENCY_OUTAGE');
}

async function runExpiry(page: Page) {
  await signIn(page);
  await consent(page, ['B']);
  const [subscription] = liveSubscriptions(await readSubscriptions('B'));
  if (!subscription) throw new Error('No active lease was created for the expiry test.');
  const expires = Date.parse(subscription.expires_at);
  if (!Number.isFinite(expires) || expires <= Date.now() || expires - Date.now() > 15 * 60_000) {
    throw new Error('The owned lease did not have the expected bounded lifetime.');
  }
  const context = page.context();
  await page.goto('about:blank');
  await page.setContent('<main><h1>CAX idle expiry check is running</h1><p>You can leave this window open. The test will finish after the 15 minute idle period.</p></main>');
  const idleDeadline = Math.max(expires + 5_000, Date.now() + 15 * 60_000 + 1_000);
  console.log('CAX_IDLE_WAIT');
  await new Promise(resolve => setTimeout(resolve, idleDeadline - Date.now()));
  expect((await context.request.get(portal + '/api/my-services')).status()).toBe(401);
  const retained = (await readSubscriptions('B')).find(row => row.handle === subscription.handle);
  expect(!retained || retained.expired || retained.retired).toBe(true);
  console.log('CAX_RETIREMENT_EXPIRY');
}
