import { expect, test, type Page } from '@playwright/test';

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
  expect(returned.searchParams.get('auth_error')).toBe('cancelled');
  expect(returned.searchParams.has('code')).toBe(false);
  await expectAnonymous(page);
  const replay = new URL(callback);
  replay.searchParams.set('state', request.searchParams.get('state')!);
  replay.searchParams.set('error', 'access_denied');
  expect((await page.request.get(replay.toString(), { maxRedirects: 0 })).status()).toBe(400);
});
