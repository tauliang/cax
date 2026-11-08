import { expect, test, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import type { components } from '../src/api/generated';
import { expectRealAuthOnlyPolicy } from './logingov-live-policy';
import { expectRealScheduledGrant } from './logingov-live-timed';
import { expectEveryReviewerRouteDeniesCitizen, reviewerControl } from './reviewer-denials';

const portal = process.env.CAX_FULLSTACK_URL ?? 'http://cax.localhost:18080';
const issuer = 'https://idp.int.identitysandbox.gov/';
const callback = process.env.LOGIN_GOV_REDIRECT_URI ?? 'http://gateway.localhost:18081/auth/logingov/callback';
const clientID = process.env.LOGIN_GOV_CLIENT_ID;
const signInLabel = 'Sign in with Login.gov sandbox';

test.skip(process.env.CAX_LIVE_LOGINGOV !== '1', 'Requires explicit opt-in and running real-sandbox CAX configuration.');
test.beforeAll(() => {
  if (!clientID || clientID.startsWith('REPLACE_')) throw new Error('Set the registered sandbox LOGIN_GOV_CLIENT_ID before running live tests.');
});

async function begin(page: Page) {
  await page.goto(portal + '/');
  await expect(page.getByRole('link', { name: signInLabel })).toBeVisible();
  const outgoing = page.waitForRequest(request => {
    const url = new URL(request.url());
    return url.origin === new URL(issuer).origin && url.pathname === '/openid_connect/authorize';
  });
  await page.getByRole('link', { name: signInLabel }).click();
  const request = await outgoing;
  await page.waitForLoadState('domcontentloaded');
  // Do not attach the request URL, state, nonce or cookies to reports.
  return new URL(request.url());
}

async function expectAnonymous(page: Page) {
  const sessionResponse = await page.request.get(portal + '/api/session');
  expect(sessionResponse.status()).toBe(200);
  const session = await sessionResponse.json();
  expect(session.authenticated).toBe(false);
  expect(session.csrf_token).toBe('');
  expect((await page.request.get(portal + '/api/my-services')).status()).toBe(401);
}

test('live configuration keeps public services usable without a private session', async ({ page }) => {
  const response = await page.goto(portal + '/');
  expect(response?.headers()['cache-control']).toContain('no-store');
  await expect(page.getByRole('link', { name: signInLabel })).toBeVisible();
  const catalog = await (await page.request.get(portal + '/api/catalog')).json();
  expect(catalog.authentication_provider).toBe('logingov');
  expect(catalog.services.every((service: { simulation: boolean }) => service.simulation)).toBe(true);
  for (const checkbox of await page.getByRole('checkbox').all()) await expect(checkbox).not.toBeChecked();
  await expectAnonymous(page);
  expect(await page.evaluate(() => [localStorage.length, sessionStorage.length])).toEqual([0, 0]);
});

test('registered catalog shows Login.gov requirements for every service action', async ({ page }) => {
  await page.goto(portal + '/');
  const response = await page.request.get(portal + '/api/catalog');
  expect(response.status()).toBe(200);
  const catalog = await response.json() as components['schemas']['Catalog'];
  expect(catalog.authentication_provider).toBe('logingov');
  expect(catalog.services.map(service => service.id).sort()).toEqual(['fafsa', 'health', 'irs-tax', 'retirement']);
  const copy = {
    auth_only_sufficient: 'Login.gov basic sign-in meets this requirement.',
    stronger_required: 'This action requires stronger verification.',
    unknown: 'Login.gov compatibility is unknown.',
  };
  for (const service of catalog.services) {
    const requirements = service.action_requirements ?? [];
    expect(requirements.map(requirement => requirement.action).sort()).toEqual([...service.allowed_actions].sort());
    const card = page.getByRole('article').filter({ has: page.getByRole('heading', { name: service.name, exact: true }) });
    await card.getByText('Login.gov requirements by action', { exact: true }).click();
    const items = card.getByRole('listitem');
    await expect(items).toHaveCount(requirements.length);
    for (const [index, requirement] of requirements.entries()) {
      await expect(items.nth(index)).toContainText(copy[requirement.assurance_hint]);
    }
  }
  await expectAnonymous(page);
});

test('real authorization request uses configured client, callback and independent state/nonce', async ({ page }) => {
  const request = await begin(page);
  expect(request.origin).toBe(new URL(issuer).origin);
  for (const [name, value] of Object.entries({ client_id: clientID!, redirect_uri: callback, response_type: 'code', scope: 'openid', acr_values: 'urn:acr.login.gov:auth-only', prompt: 'select_account' })) {
    expect(request.searchParams.get(name), 'Authorization parameter: ' + name).toBe(value);
  }
  const state = request.searchParams.get('state') ?? '';
  const nonce = request.searchParams.get('nonce') ?? '';
  expect(/^[A-Za-z0-9_-]{43}$/.test(state)).toBe(true);
  expect(/^[A-Za-z0-9_-]{43}$/.test(nonce)).toBe(true);
  expect(state === nonce).toBe(false);
  expect(['client_secret', 'client_assertion', 'access_token', 'id_token'].some(name => request.searchParams.has(name))).toBe(false);
  await expectAnonymous(page);
});

test('forged and inactive-provider callbacks cannot create a session', async ({ page }) => {
  const request = await begin(page);
  const forged = new URL(callback);
  forged.searchParams.set('state', 'unrelated-browser-state');
  forged.searchParams.set('code', 'not-a-real-authorization-code');
  expect((await page.request.get(forged.toString(), { maxRedirects: 0 })).status()).toBe(400);
  const inactive = new URL('/auth/idme/callback', callback);
  inactive.searchParams.set('state', request.searchParams.get('state')!);
  inactive.searchParams.set('code', 'not-a-real-authorization-code');
  expect((await page.request.get(inactive.toString(), { maxRedirects: 0 })).status()).toBe(404);
  await expectAnonymous(page);
});

async function expectAccessibleRecovery(page: Page) {
  const { violations } = await new AxeBuilder({ page }).analyze();
  const failures = violations.filter(violation => violation.impact === 'serious' || violation.impact === 'critical');
  expect(failures.map(violation => violation.id)).toEqual([]);
}

test('registered application reaches Login.gov sign-in and cancellation returns safely to CAX', async ({ page }) => {
  const request = await begin(page);
  const mismatch = page.getByText(/redirect_uri does not match registered redirect_uri/i);
  expect(await mismatch.count(), 'Register the configured callback in the Login.gov sandbox Partner Portal.').toBe(0);
  await expect(page.getByRole('heading', { name: 'Sign in for existing users' })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Email address', exact: true })).toBeVisible();
  await expect(page.getByLabel('Password', { exact: true })).toBeVisible();
  await page.getByRole('link', { name: /Back to Citizen Access Exchange/ }).click();
  await expect(page.getByRole('link', { name: signInLabel })).toBeVisible();
  const returned = new URL(page.url());
  expect(returned.origin).toBe(new URL(portal).origin);
  const recovery = page.getByRole('alert').filter({ hasText: 'Sign-in was cancelled.' });
  await expect(recovery).toBeFocused();
  await expect(recovery).toHaveText('Sign-in was cancelled. You can try again or keep exploring services.');
  await page.keyboard.press('Tab');
  await expect(page.getByRole('link', { name: 'Try Login.gov sign-in again' })).toBeFocused();
  await expectAccessibleRecovery(page);
  await expect.poll(() => new URL(page.url()).search).toBe('');
  expect(returned.searchParams.has('code')).toBe(false);
  await expectAnonymous(page);
  const replay = new URL(callback);
  replay.searchParams.set('state', request.searchParams.get('state')!);
  replay.searchParams.set('error', 'access_denied');
  expect((await page.request.get(replay.toString(), { maxRedirects: 0 })).status()).toBe(400);
});

test('registered callback failure focuses a sanitized recovery message', async ({ page }) => {
  const request = await begin(page);
  const failure = new URL(callback);
  const marker = 'provider-error-details-must-stay-private';
  failure.searchParams.set('state', request.searchParams.get('state')!);
  failure.searchParams.set('error', 'server_error');
  failure.searchParams.set('error_description', marker);
  await page.goto(failure.toString());
  const recovery = page.getByRole('alert').filter({ hasText: 'Sign-in could not be completed.' });
  await expect(recovery).toBeFocused();
  await expect(recovery).toHaveText('Sign-in could not be completed. Try again when you are ready.');
  expect(await page.getByText(marker, { exact: false }).count()).toBe(0);
  await expectAccessibleRecovery(page);
  await expect.poll(() => new URL(page.url()).search).toBe('');
  await expectAnonymous(page);
});

test('human-assisted Login.gov return focuses My Services', async ({ page }) => {
  test.skip(process.env.CAX_LIVE_LOGINGOV_FOCUS !== '1', 'Requires a human sandbox sign-in.');
  test.setTimeout(510_000);
  await page.goto(portal + '/');
  console.log('CAX_FOCUS_BROWSER_READY');
  try {
    await page.waitForURL(url => url.origin === new URL(portal).origin && url.pathname === '/my-services', { timeout: 480_000 });
    await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'My Services', exact: true })).toBeFocused();
  } catch {
    throw new Error('Authenticated dashboard focus was not observed.');
  }
});

test('human-assisted citizen sign-in grants no reviewer privileges', async ({ page, request }) => {
  test.skip(process.env.CAX_LIVE_LOGINGOV_REVIEWER !== '1', 'Requires a human sandbox sign-in and an owned synthetic request.');
  test.setTimeout(600_000);
  const credential = process.env.CAX_LIVE_REVIEWER_CREDENTIAL_FILE;
  if (!credential) throw new Error('Set the private owning reviewer credential path.');
  const reviewer = new URL(portal);
  reviewer.hostname = 'review-agency-a.localhost';
  reviewer.port = String(Number(reviewer.port) + 20);
  if (reviewer.protocol !== 'http:' || new URL(portal).hostname !== 'cax.localhost' || !new URL(portal).port)
    throw new Error('Use an owned local registered sandbox with an explicit CAX port.');
  const reviewerOrigin = reviewer.origin;
  await page.goto(portal + '/');
  console.log('CAX_BROWSER_READY: Use Sign in with Login.gov sandbox and complete MFA in this Chrome window.');
  try {
    await page.waitForURL(url => url.origin === new URL(portal).origin && url.pathname === '/my-services', { timeout: 480_000 });
    await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible();
  } catch {
    throw new Error('No human-assisted return to the local CAX My Services page was observed.');
  }
  console.log('CAX_REAL_SESSION: authenticated portal return observed');
  const requestID = process.env.CAX_LIVE_REVIEW_REQUEST_ID || await openRetirementRequest(page);
  if (process.env.CAX_LIVE_LOGINGOV_AUTH_ONLY === '1') {
    await connectRetirement(page);
    await expectAuthOnlyRejectsUpgrade(page);
    console.log('CAX_AUTH_ONLY: authenticated forged upgrade and fixture routes rejected');
  }
  const control = await reviewerControl(request, reviewerOrigin, credential, requestID);
  const before = await control.snapshot();
  expect(before.state === 'pending', 'The reviewer test requires a pending synthetic request.').toBe(true);
  await expectEveryReviewerRouteDeniesCitizen(page, portal, reviewerOrigin, requestID, control.accountID);
  expect(await control.snapshot()).toEqual(before);
  console.log('CAX_REVIEWER_DENIAL: nine protected operations rejected');
  if (process.env.CAX_LIVE_LOGINGOV_TIMED === '1') {
    await expectRealScheduledGrant(page, portal, control.approve);
    console.log('CAX_TIMED_GRANT: pre-start denial, active resource and expiry denial verified');
  }
  const policyKeys = process.env.CAX_LIVE_AUTH_ONLY_POLICY_KEYS;
  if (policyKeys) {
    await expectRealAuthOnlyPolicy(page, request, portal, policyKeys);
    console.log('CAX_ASSURANCE_POLICY: active grants blocked for unknown freshness and stronger assurance');
  }
});

async function connectRetirement(page: Page) {
  const connected = page.getByRole('button', { name: 'Disconnect Retirement Services Demo', exact: true });
  if (await connected.isVisible()) return;
  await page.getByRole('checkbox', { name: 'Select Retirement Services Demo', exact: true }).check();
  await page.getByRole('button', { name: 'Allow selected status checks' }).click();
  await expect(connected).toBeVisible();
}

async function openRetirementRequest(page: Page) {
  await connectRetirement(page);
  await page.getByRole('button', { name: 'Request access to Retirement Services Demo' }).click();
  const response = page.waitForResponse(result => {
    const url = new URL(result.url());
    return url.origin === new URL(portal).origin && url.pathname === '/api/services/retirement/requests' && result.request().method() === 'POST';
  });
  await page.getByRole('button', { name: 'Confirm request access' }).click();
  const request = await (await response).json();
  if (request.state !== 'pending' || typeof request.id !== 'string') {
    throw new Error('CAX did not return a pending synthetic request.');
  }
  return request.id as string;
}

async function expectAuthOnlyRejectsUpgrade(page: Page) {
  const card = page.getByRole('article').filter({ has: page.getByRole('heading', { name: 'Retirement Services Demo', exact: true }) });
  await card.getByText('Login.gov requirements by action').click();
  await expect(card.getByText('Check status: Login.gov basic sign-in meets this requirement.')).toBeVisible();
  const session = await (await page.request.get(portal + '/api/session')).json();
  if (session.authenticated !== true || typeof session.csrf_token !== 'string' || !session.csrf_token) {
    throw new Error('The forged upgrade probe requires a current citizen session.');
  }
  const attack = await page.request.post(portal + '/api/services/retirement/launch', {
    headers: { Origin: portal, 'X-CSRF-Token': session.csrf_token },
    data: { confirmed: true, purpose: 'launch', ial: 2, aal: 2, auth_time: new Date().toISOString() },
  });
  expect(attack.status()).toBe(400);
  for (const path of ['/authorize', '/synthetic/authorize', '/synthetic/.well-known/openid-configuration']) {
    expect((await page.request.get(new URL(path, callback).href, { maxRedirects: 0 })).status()).toBe(404);
  }
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible();
}
