import { join } from 'node:path';
import { expect, type APIRequestContext, type Page } from '@playwright/test';
import { reviewerControl } from './reviewer-denials';

const cases = [
  { id: 'health', name: 'Health Coverage Demo', agency: 'agency-b', offset: 21,
    kind: 'fresh_authentication', declaration: 'Login.gov compatibility is unknown.' },
  { id: 'fafsa', name: 'FAFSA Application Demo', agency: 'agency-c', offset: 22,
    kind: 'authentication_assurance', declaration: 'This action requires stronger verification.' },
] as const;

export async function expectRealAuthOnlyPolicy(page: Page, reviewer: APIRequestContext, portal: string, keys: string) {
  await page.goto(portal + '/my-services');
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible();
  for (const item of cases) {
    const card = page.getByRole('article').filter({ has: page.getByRole('heading', { name: item.name, exact: true }) });
    await card.getByText('Login.gov requirements by action').click();
    await expect(card.getByText('Open service: ' + item.declaration)).toBeVisible();
    await page.getByRole('checkbox', { name: 'Select ' + item.name, exact: true }).check();
  }
  await page.getByRole('button', { name: 'Allow selected status checks' }).click();

  const session = await (await page.request.get(portal + '/api/session')).json();
  if (session.authenticated !== true || typeof session.csrf_token !== 'string' || !session.csrf_token) {
    throw new Error('The assurance policy probe requires a current citizen session.');
  }
  const headers = { Origin: portal, 'X-CSRF-Token': session.csrf_token };

  for (const item of cases) {
    const requestURL = portal + '/api/services/' + item.id + '/requests';
    await page.getByRole('button', { name: 'Request access to ' + item.name }).click();
    const created = page.waitForResponse(response => response.url() === requestURL && response.request().method() === 'POST');
    await page.getByRole('button', { name: 'Confirm request access' }).click();
    const result = await (await created).json();
    if (result.state !== 'pending' || typeof result.id !== 'string') {
      throw new Error('The assurance policy case requires a pending synthetic request.');
    }

    const origin = new URL(portal);
    origin.hostname = 'review-' + item.agency + '.localhost';
    origin.port = String(Number(origin.port) + item.offset);
    const control = await reviewerControl(reviewer, origin.origin, join(keys, item.agency, 'reviewer.json'), result.id);
    expect(await control.approve()).toBe(200);
    expect((await control.snapshot()).grant).toBe('active');

    const denied = await page.request.post(portal + '/api/services/' + item.id + '/launch', {
      headers, data: { confirmed: true, purpose: 'launch' }, maxRedirects: 0,
    });
    expect(denied.status()).toBe(403);
    const offer = await denied.json();
    expect(offer.code).toBe('assurance_required');
    expect(offer.verification_requirements.map((r: { kind: string }) => r.kind)).toEqual([item.kind]);
    expect(offer.next_steps.some((step: { kind: string }) => step.kind === 'contact_agency')).toBe(true);
    expect('url' in offer).toBe(false);
    if (item.id === 'fafsa') await expectUnsupportedContinuation(page, portal);
  }
}

async function expectUnsupportedContinuation(page: Page, portal: string) {
  await page.reload();
  await expect(page.getByRole('button', { name: 'Continue verification' })).toBeVisible();
  let providerRequests = 0;
  const pattern = 'https://idp.int.identitysandbox.gov/**';
  const intercept = (route: import('@playwright/test').Route) => {
    providerRequests++;
    return route.abort();
  };
  await page.route(pattern, intercept);
  try {
    const reply = page.waitForResponse(response => {
      const url = new URL(response.url());
      return url.origin === portal && /^\/api\/v2\/verifications\/[^/]+\/begin$/.test(url.pathname);
    });
    await page.getByRole('button', { name: 'Continue verification' }).click();
    const response = await reply;
    expect(response.status()).toBe(403);
    const result = await response.json();
    expect(result.code).toBe('verification_unsupported');
    expect('url' in result).toBe(false);
    expect(await response.headerValue('location')).toBeNull();
    await expect(page.getByText(/This provider profile cannot currently meet the agency requirement/)).toBeVisible();
    expect(providerRequests).toBe(0);
    expect(new URL(page.url()).origin).toBe(portal);
  } finally {
    await page.unroute(pattern, intercept);
  }
}
