import { expect, test, type Page, type Locator } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// Browser tests for the real SPA with controlled HTTP responses. This fixture is
// not ID.me authentication or proof of the agency/gateway trust boundaries.
async function fixture(page: Page, college = false, provider: 'idme' | 'logingov' = 'idme') {
  let authenticated = false;
  let active = false;
  let requestState = 'pending';
  const selected = new Set<string>();
 let bundles:Record<string,string[]>={},manual:string[]=[],revision=0;
  const calls: { path: string; method: string; body: unknown; csrf: string | undefined; key: string | undefined }[] = [];
  const service = (id: string, name: string) => ({ id, name, agency: name + ' Agency', description: 'A clearly simulated planning service.', simulation: true, support_url: 'https://example.test/support', allowed_actions: ['status', 'request_access', 'launch'] });
  const services = [service('retirement', 'Retirement Services Demo'), service('health', 'Health Coverage Demo')];
  if (college) services.push(service('fafsa', 'FAFSA Application Demo'), service('irs-tax', 'IRS Tax Records Demo'));
  await page.route('**/auth/login', async route => {
    authenticated = true;
    await route.fulfill({ status: 302, headers: { Location: provider === 'logingov' ? '/my-services' : '/' } });
  });
  await page.route('http://127.0.0.1:4173/api/**', async route => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    const method = req.method();
    const body = req.postDataJSON();
    calls.push({ path, method, body, csrf: req.headers()['x-csrf-token'], key: req.headers()['idempotency-key'] });
    const json = async (value: unknown) => route.fulfill({ json: value, headers: { 'Cache-Control': 'no-store' } });
    const expiry = new Date(Date.now() + 3_600_000).toISOString();
    const access = () => ({ id: 'request-one', service_id: 'retirement', state: requestState, created_at: new Date().toISOString(), updated_at: new Date().toISOString() });
    if (path === '/api/catalog') return json({ authentication_provider: provider, services, bundles: [{ id: 'planning', version: '1', name: 'Retirement Planning Demo', description: 'The same public suggestions for everyone.', service_ids: ['retirement', 'health'] }, ...(college ? [{ id: 'college-student-demo', version: '1', name: 'College Student Demo', description: 'Explore simulated student aid and tax records.', service_ids: ['fafsa', 'irs-tax'] }, { id: 'veteran-demo', version: '1', name: 'Veteran Demo', description: 'Synthetic recommendations.', service_ids: ['health', 'irs-tax'] }, { id: 'parent-caregiver-demo', version: '1', name: 'Parent/Caregiver Demo', description: 'Synthetic recommendations.', service_ids: ['health', 'irs-tax'] }, { id: 'job-transition-demo', version: '1', name: 'Job Transition Demo', description: 'Synthetic recommendations.', service_ids: ['health', 'irs-tax', 'retirement'] }] : [])] });
    if (path === '/api/session') return json({ authenticated, csrf_token: authenticated ? 'fixture-csrf' : '', expires_at: expiry });
    if (!authenticated) return route.fulfill({ status: 401, json: { code: 'unauthenticated', message: 'Sign in' } });
    if(path==='/api/selections'){if(method==='PUT'){bundles=body.bundles;manual=body.manual_service_ids;revision++;const owners=new Set([...manual,...Object.values(bundles).flat()]);for(const id of selected)if(!owners.has(id))selected.delete(id);}return json({revision,bundles,manual_service_ids:manual,connected_service_ids:[...selected],pending_withdrawals:[],pending_activations:[],pending_request_services:[]});}
    if (path === '/api/consents') { for (const id of body.service_ids) selected.add(id); return json({ id: 'consent-one', purpose: 'status', service_ids: body.service_ids, expires_at: expiry }); }
    if (path.startsWith('/api/consents/')) { const id=path.split('/').at(-1)!;selected.delete(id);manual=manual.filter(s=>s!==id);bundles=Object.fromEntries(Object.entries(bundles).map(([owner,ids])=>[owner,ids.filter(s=>s!==id)]));revision++; return route.fulfill({ status: 204 }); }
    if (path === '/api/my-services') return json({ statuses: [...selected].map(service_id => ({ service_id, state: active ? 'active' : 'unconnected', effect: active ? 'allow' : 'action_required', allowed_actions: active ? ['launch'] : ['request_access'], reason_code: active ? 'grant_active' : 'request_access', policy_version: '1', decision_ref: 'fixture-decision', checked_at: new Date().toISOString(), valid_until: expiry })) });
    if (path.endsWith('/requests')) return json(access());
    if (path.includes('/requests/')) { if (method === 'DELETE') requestState = 'cancelled'; return json(access()); }
    if (path.endsWith('/launch')) return json({ url: '/launch/retirement?intent=fixture-opaque' });
    if (path === '/api/logout') { authenticated = false; selected.clear();bundles={};manual=[];revision=0; return route.fulfill({ status: 204 }); }
    return route.fulfill({ status: 404 });
  });
  await page.route('**/launch/**', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><title>Simulated resource</title></head><body><main><h1>Protected simulated resource</h1></main></body></html>' }));
  return { calls, approve: () => { active = true; } };
}
async function activate(locator: Locator) { await expect(locator).toBeEnabled(); await locator.focus(); await locator.press('Enter'); }
async function axe(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze();
  expect(results.violations.filter(violation => violation.impact === 'critical' || violation.impact === 'serious')).toEqual([]);
}

test('discovery keeps Login.gov and demo bundles usable at 320px', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 780 });
  const app = await fixture(page, true, 'logingov');
  await page.goto('/');
  const header = page.getByRole('banner');
  await expect(header.getByRole('link', { name: 'Sign in with Login.gov', exact: true })).toBeInViewport();
  await expect(header.getByRole('link', { name: 'My Services' })).toBeInViewport();
  await activate(header.getByRole('link', { name: 'Explore services' }));
  const explore = page.getByRole('region', { name: 'Explore services', exact: true });
  const student = explore.getByRole('article', { name: 'College Student Demo' });
  const fafsa = explore.getByRole('article', { name: 'FAFSA Application Demo' });
  await expect(student.getByRole('heading')).toBeVisible();
  expect((await student.boundingBox())!.y).toBeLessThan((await fafsa.boundingBox())!.y);
  await expect(fafsa.getByText('Service ID: fafsa', { exact: true })).toBeHidden();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.evaluate(() => { document.body.style.zoom = '2'; });
  const recommendations = student.getByRole('group', { name: 'Edit your recommendations' });
  await expect(recommendations).toBeVisible();
  const legendFits = await recommendations.evaluate(group => {
    const legend = group.querySelector('legend')!;
    return legend.getBoundingClientRect().right <= group.getBoundingClientRect().right;
  });
  expect(legendFits).toBe(true);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  expect([...new Set(app.calls.map(call => call.path))].sort()).toEqual(['/api/catalog', '/api/session']);
});

test('selected bundle leads to permission review before any status check', async ({ page }) => {
  const app = await fixture(page, true, 'logingov');
  await page.goto('/');
  await activate(page.getByRole('link', { name: 'Sign in with Login.gov' }));
  const bundle = page.getByRole('article', { name: 'College Student Demo' });
  await bundle.getByRole('checkbox', { name: 'Recommend FAFSA Application Demo' }).check();
  await activate(bundle.getByRole('button', { name: 'Use selected recommendations' }));
  await activate(bundle.getByRole('link', { name: 'Review status permission' }));
  const review = page.getByRole('region', { name: 'Review status permission' });
  await expect(review.getByRole('heading', { name: 'Review status permission' })).toBeFocused();
  await expect(review.getByRole('heading', { name: 'FAFSA Application Demo' })).toBeVisible();
  await expect(review.getByText('FAFSA Application Demo Agency', { exact: true })).toBeVisible();
  await expect(review.getByText(/15 minutes without checking or updating a service/)).toBeVisible();
  await expect(review.getByRole('heading', { name: 'IRS Tax Records Demo' })).toHaveCount(0);
  expect(app.calls.filter(call => call.path === '/api/consents' || call.path === '/api/my-services')).toHaveLength(0);
  await activate(review.getByRole('button', { name: 'Allow selected status checks' }));
  await expect(page.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toBeVisible();
  expect(app.calls.filter(call => call.path === '/api/consents').map(call => call.body))
    .toEqual([{ service_ids: ['fafsa'], purpose: 'status' }]);
});

test('HTTP fixture: keyboard journey, private state, confirmations, and accessible views', async ({ page }) => {
  const app = await fixture(page);
  await page.goto('/');
  await expect(page.getByRole('link', { name: 'Sign in with ID.me sandbox' })).toBeVisible();
  await axe(page);
  await activate(page.getByRole('link', { name: 'Sign in with ID.me sandbox' }));
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
  const recommend = page.getByRole('checkbox', { name: 'Recommend Retirement Services Demo' });
  await recommend.focus(); await recommend.press('Space');
  await activate(page.getByRole('button', { name: 'Use selected recommendations' }));
  await expect(page.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).toBeChecked();
  expect(app.calls.filter(call => call.path === '/api/my-services')).toHaveLength(0);
  await activate(page.getByRole('button', { name: 'Allow selected status checks' }));
  const requestButton = page.getByRole('button', { name: 'Request access to Retirement Services Demo' });
  await expect(requestButton).toBeVisible();
  await page.evaluate(()=>{document.body.style.zoom='2'}); await expect(requestButton).toBeVisible();
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=document.documentElement.clientWidth)).toBe(true);
  await page.evaluate(()=>{document.body.style.zoom=''});
  await page.locator('#my-services').scrollIntoViewIfNeeded();
  await axe(page);
  await activate(requestButton);
  await expect(page.getByRole('button', { name: 'Go back' })).toBeFocused();
  await activate(page.getByRole('button', {name:'Go back'})); await expect(requestButton).toBeFocused();
  await activate(requestButton); await expect(page.getByRole('button', { name: 'Go back' })).toBeFocused();
  await axe(page);
  await page.keyboard.press('Tab');
  await expect(page.getByRole('button', { name: 'Confirm request access' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByText('Request pending', { exact: true })).toBeVisible();
  await activate(page.getByRole('button', { name: 'Check request for Retirement Services Demo' }));
  await activate(page.getByRole('button', { name: 'Cancel request for Retirement Services Demo' }));
  await expect(page.getByText('Request cancelled', { exact: true })).toBeVisible();
  await activate(page.getByRole('button', { name: 'List view' }));
  await expect(page.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible(); await axe(page);
  await page.evaluate(()=>{document.body.style.zoom='2'});
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=document.documentElement.clientWidth)).toBe(true);
  await expect(page.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();
  await page.evaluate(()=>{document.body.style.zoom=''});
  await activate(page.getByRole('button', { name: 'Hide private details' }));
  await expect(page.getByRole('button', { name: 'Disconnect Retirement Services Demo' })).toHaveCount(0);
  await activate(page.getByRole('button', { name: 'Show private details' }));
  app.approve();
  await activate(page.getByRole('button', { name: 'Refresh statuses' }));
  await page.evaluate(()=>{document.body.style.zoom='2'}); await expect(page.getByRole('button', { name: 'Open Retirement Services Demo' })).toBeVisible();
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=document.documentElement.clientWidth)).toBe(true);
  await page.evaluate(()=>{document.body.style.zoom=''});
  await activate(page.getByRole('button', { name: 'Open Retirement Services Demo' }));
  await activate(page.getByRole('button', { name: 'Confirm launch' }));
  await expect(page.getByRole('heading', { name: 'Protected simulated resource' })).toBeVisible();
  const transaction = app.calls.find(call => call.path.endsWith('/requests') && call.method === 'POST')!;
  expect(transaction.body).toEqual({ confirmed: true, purpose: 'request_access' });
  expect(transaction.csrf).toBe('fixture-csrf');
  expect(transaction.key!.length).toBeGreaterThanOrEqual(16);
  await page.goto('/');
  await expect(page.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).toBeChecked();
  await activate(page.getByRole('button', { name: 'Sign out' }));
  await expect(page.getByRole('link', { name: 'Sign in with ID.me sandbox' })).toBeVisible();
  await page.goBack();
  await page.goForward();
  await expect(page.getByRole('button', { name: 'Disconnect Retirement Services Demo' })).toHaveCount(0);
  expect(await page.evaluate(() => ({ local: localStorage.length, session: sessionStorage.length }))).toEqual({ local: 0, session: 0 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('HTTP fixture: session expiry clears consent and never silently resubmits', async ({ page }) => {
  const app = await fixture(page);
  await page.goto('/');
  await activate(page.getByRole('link', { name: 'Sign in with ID.me sandbox' }));
  await page.getByRole('checkbox', { name: 'Select Retirement Services Demo' }).check();
  await activate(page.getByRole('button', { name: 'Allow selected status checks' }));
  await expect(page.getByRole('button', { name: 'Disconnect Retirement Services Demo' })).toBeVisible();
  await page.route('**/api/my-services', route => route.fulfill({ status: 401, json: { code: 'expired', message: 'Session expired' } }));
  await activate(page.getByRole('button', { name: 'Refresh statuses' }));
  await expect(page.getByRole('alert')).toContainText('Your session ended');
  await expect(page.getByRole('link', { name: 'Sign in with ID.me sandbox' })).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
  expect(app.calls.filter(call => call.path.endsWith('/requests'))).toHaveLength(0);
  await axe(page);
});

for (const [outcome, message] of [
  ['cancelled', 'Sign-in was cancelled.'],
  ['authentication_failed', 'Sign-in could not be completed.'],
]) {
  test(`HTTP fixture: Login.gov recovery and keyboard retry after ${outcome}`, async ({ page }) => {
    const app = await fixture(page, false, 'logingov');
    await page.goto('/?auth_error=' + outcome);
    const alert = page.getByRole('alert').filter({ hasText: message });
    await expect(alert).toBeFocused();
    await axe(page);
    await page.keyboard.press('Tab');
    await expect(page.getByRole('link', { name: 'Try Login.gov sign-in again' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('heading', { name: 'My Services', exact: true })).toBeFocused();
    await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible();
    expect(app.calls.some(call => call.path === '/api/consents' || call.path === '/api/my-services')).toBe(false);
    await axe(page);
  });
}


test('HTTP fixture: independent college bundle at desktop and mobile widths', async ({ page }) => {
  const app = await fixture(page, true);
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'College Student Demo', exact: true })).toBeVisible();
  expect(await page.getByRole('checkbox').evaluateAll(boxes => boxes.every(box => !(box as HTMLInputElement).checked))).toBe(true);
  await activate(page.getByRole('link', { name: 'Sign in with ID.me sandbox' }));
  const college = page.getByRole('article', { name: 'College Student Demo' });
  const retirement = page.getByRole('article', { name: 'Retirement Planning Demo' });
  await college.getByRole('checkbox', { name: 'Recommend FAFSA Application Demo' }).check();
  await activate(college.getByRole('button', { name: 'Use selected recommendations' }));
  await retirement.getByRole('checkbox', { name: 'Recommend Health Coverage Demo' }).check();
  await activate(retirement.getByRole('button', { name: 'Use selected recommendations' }));
  await expect(page.getByRole('checkbox', { name: 'Select FAFSA Application Demo' })).toBeChecked();
  await expect(page.getByRole('checkbox', { name: 'Select Health Coverage Demo' })).toBeChecked();
  expect(app.calls.some(call => call.method === 'POST')).toBe(false);
  await activate(page.getByRole('button', { name: 'Allow selected status checks' }));
  await expect(page.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toBeVisible();
  await activate(college.getByRole('button', { name: 'Deactivate bundle' }));
  await expect(page.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Disconnect Health Coverage Demo' })).toBeVisible();
  await axe(page);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});


test('HTTP fixture: anonymous discovery shows all five bundles without protected calls', async ({ page }) => {
  const app = await fixture(page, true);
  await page.goto('/');
  for (const name of ['Retirement Planning Demo', 'College Student Demo', 'Veteran Demo', 'Parent/Caregiver Demo', 'Job Transition Demo']) {
    await expect(page.getByText(name, { exact: true })).toBeVisible();
  }
  expect([...new Set(app.calls.map(call => call.path))].sort()).toEqual(['/api/catalog', '/api/session']);
});
