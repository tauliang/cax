import { expect, type Page } from '@playwright/test';

type GrantSchedule = { starts_at: string; expires_at: string };

export async function expectRealScheduledGrant(
  page: Page,
  portal: string,
  approve: (schedule: GrantSchedule) => Promise<number>,
) {
  const context = page.context();
  const resourceOrigin = new URL(portal);
  resourceOrigin.hostname = 'agency-a.localhost';
  resourceOrigin.port = String(Number(resourceOrigin.port) + 2);
  const resourceURL = resourceOrigin.origin + '/resource';
  const action = page.getByRole('button', { name: 'Open Retirement Services Demo', exact: true });
  const launchPath = '/api/services/retirement/launch';

  async function refresh() {
    const response = page.waitForResponse(r => r.url() === portal + '/api/my-services');
    await page.getByRole('button', { name: 'Refresh statuses' }).click();
    expect((await response).status()).toBe(200);
  }

  await page.goto(portal + '/my-services');
  await expect(page.getByRole('button', { name: 'Disconnect Retirement Services Demo' })).toBeVisible();

  const start = Date.now() + 12_000;
  const end = start + 30_000;
  expect(await approve({ starts_at: new Date(start).toISOString(), expires_at: new Date(end).toISOString() })).toBe(200);
  await refresh();
  await expect(page.getByText('Wait for activation.')).toBeVisible();
  await expect(action).toHaveCount(0);
  expect((await page.request.get(resourceURL)).status()).toBe(403);
  expect(Date.now()).toBeLessThan(start);

  await page.waitForTimeout(Math.max(0, start - Date.now() + 150));
  await refresh();
  await expect(action).toBeVisible();
  await action.click({ timeout: 5_000 });
  const launch = page.waitForResponse(r => r.url() === portal + launchPath && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Confirm launch' }).click();
  expect((await launch).status()).toBe(200);
  await expect(page.getByRole('heading', { name: 'Demonstration resource' })).toBeVisible();
  expect(Date.now()).toBeLessThan(end);

  const stale = await context.newPage();
  try {
    await stale.goto(portal + '/my-services');
    const staleAction = stale.getByRole('button', { name: 'Open Retirement Services Demo', exact: true });
    await expect(staleAction).toBeVisible();
    const session = await (await stale.request.get(portal + '/api/session')).json();
    if (session.authenticated !== true || typeof session.csrf_token !== 'string' || !session.csrf_token) {
      throw new Error('The stale launch probe requires a current citizen session.');
    }
    await stale.waitForTimeout(Math.max(0, end - Date.now() + 150));
    // The expiry event can remove the open action. Attempt the same confirmed
    // operation at the API boundary to check that an old UI cannot bypass it.
    const denied = await stale.request.post(portal + launchPath, {
      headers: { Origin: portal, 'X-CSRF-Token': session.csrf_token },
      data: { confirmed: true, purpose: 'launch' },
    });
    expect(denied.status()).toBe(403);
    expect((await page.reload())?.status()).toBe(403);
  } finally {
    await stale.close();
  }
}
