import React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import '@testing-library/jest-dom/vitest';
import App from './App';
import type { components } from './api/generated';

type Schema = components['schemas'];
const expires = () => new Date(Date.now() + 3_600_000).toISOString();
const catalog: Schema['Catalog'] = {
  services: [
    { id: 'retirement', name: 'Retirement Services Demo', agency: 'Retirement Agency Demo', description: 'Plan a simulated retirement.', support_url: 'https://example.test/retirement/support', simulation: true, allowed_actions: ['status', 'request_access', 'launch'] },
    { id: 'health', name: 'Health Coverage Demo', agency: 'Health Agency Demo', description: 'Explore simulated health coverage.', support_url: 'https://example.test/health/support', simulation: true, allowed_actions: ['status', 'request_access', 'launch'] },
  ],
  bundles: [{ id: 'planning', version: '1', name: 'Retirement Planning Demo', description: 'Public recommendations for planning ahead.', service_ids: ['retirement', 'health'] }],
};
const status = (id = 'retirement', state: Schema['ServiceState'] = 'unconnected', effect: Schema['Effect'] = 'action_required', actions = ['request_access']): Schema['ServiceStatus'] => ({ service_id: id, state, effect, allowed_actions: actions, reason_code: 'no_grant', policy_version: '1', decision_ref: 'decision-1', checked_at: new Date().toISOString(), valid_until: expires() });
const request = (state: Schema['AccessRequest']['state'] = 'pending'): Schema['AccessRequest'] => ({ id: 'request-one', service_id: 'retirement', state, created_at: new Date().toISOString(), updated_at: new Date().toISOString() });
const response = (data?: unknown, code = 200) => new Response(data === undefined ? null : JSON.stringify(data), { status: code, headers: { 'Content-Type': 'application/json' } });
type Call = { url: string; method: string; headers: Headers; body: unknown };
function fixture(options: { authenticated?: boolean; statuses?: Schema['ServiceStatus'][]; handle?: (call: Call) => Response | Promise<Response> | undefined; services?: Schema['Catalog']; selections?: Schema['SelectionState'] } = {}) {
  const calls: Call[] = [];
  let selections: Schema['SelectionState']=options.selections ?? {revision:0,bundles:{},manual_service_ids:[],connected_service_ids:[],pending_withdrawals:[],pending_activations:[],pending_request_services:[]};
  const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = { url: String(input), method: init?.method ?? 'GET', headers: new Headers(init?.headers), body: init?.body ? JSON.parse(String(init.body)) : undefined };
    calls.push(call);
    const override = options.handle?.(call);
    if (override) return override;
    if (call.url === '/api/catalog') return response(options.services ?? catalog);
    if (call.url === '/api/session') return response({ authenticated: options.authenticated ?? true, csrf_token: 'csrf-private', expires_at: expires() });
    if (call.url === '/api/selections') {
      if(call.method==='PUT'){const input=call.body as Schema['SelectionInput'];const owners=new Set([...input.manual_service_ids,...Object.values(input.bundles).flat()]);selections={...selections,revision:selections.revision+1,bundles:input.bundles,manual_service_ids:input.manual_service_ids,connected_service_ids:selections.connected_service_ids.filter(id=>owners.has(id))};}
      return response(selections);
    }
    if (call.url === '/api/my-services') return response({ statuses: options.statuses ?? [status()] });
    if (call.url === '/api/consents') {selections.connected_service_ids=[...new Set([...selections.connected_service_ids,...(call.body as Schema['ConsentInput']).service_ids])];return response({ id: 'consent-one', service_ids: (call.body as Schema['ConsentInput']).service_ids, purpose: 'status', expires_at: expires() });}
    if (call.url.startsWith('/api/consents/')) {const id=decodeURIComponent(call.url.split('/').at(-1)!);selections={...selections,revision:selections.revision+1,connected_service_ids:selections.connected_service_ids.filter(s=>s!==id),manual_service_ids:selections.manual_service_ids.filter(s=>s!==id),bundles:Object.fromEntries(Object.entries(selections.bundles).map(([owner,ids])=>[owner,ids.filter(s=>s!==id)]))};return response(undefined, 204);}
    if (call.url === '/api/logout') return response(undefined, 204);
    if (call.url.endsWith('/launch')) return response({ url: '/launch/retirement?intent=opaque' });
    if (call.url.endsWith('/requests')) return response(request());
    if (call.url.includes('/requests/')) return response(request(call.method === 'DELETE' ? 'cancelled' : 'pending'));
    throw new Error('Unexpected request ' + call.method + ' ' + call.url);
  });
  return { calls, fetcher };
}
async function start(options: Parameters<typeof fixture>[0] = {}) {
  const api = fixture(options);
  const user = userEvent.setup();
  render(<App fetcher={api.fetcher} />);
  await screen.findByRole('heading', { name: 'Explore services' });
  await waitFor(() => expect(screen.queryByText('Checking your session…')).not.toBeInTheDocument());
  return { ...api, user };
}
async function connect(user: ReturnType<typeof userEvent.setup>, names = ['Retirement Services Demo']) {
  for (const name of names) await user.click(screen.getByRole('checkbox', { name: 'Select ' + name }));
  await user.click(screen.getByRole('button', { name: 'Allow selected status checks' }));
  await screen.findByRole('button', { name: 'Disconnect ' + names[0] });
}
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.useRealTimers(); });

describe('CAX public catalog and explicit consent', () => {
  it('keeps the catalog public, unselected, and free of private queries', async () => {
    const { calls } = await start({ authenticated: false });
    expect(screen.getByRole('link', { name: 'Sign in with ID.me sandbox' })).toHaveAttribute('href', '/auth/login');
    expect(screen.getAllByRole('checkbox').every(box => !(box as HTMLInputElement).checked)).toBe(true);
    expect(screen.getByText(/All agencies and their services are simulated/)).toBeVisible();
    expect(calls.map(c => c.url).sort()).toEqual(['/api/catalog', '/api/session']);
  });
  it('requires explicit consent after service selection and sends only the chosen service', async () => {
    const { calls, user } = await start();
    expect(screen.getByRole('button', { name: 'Allow selected status checks' })).toBeDisabled();
    await user.click(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' }));
    expect(calls.some(c => c.url === '/api/my-services')).toBe(false);
    expect(screen.getByText(/only for this signed-in session/)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Allow selected status checks' }));
    await screen.findByRole('button', { name: 'Request access to Retirement Services Demo' });
    const consent = calls.find(c => c.url === '/api/consents')!;
    expect(consent.body).toEqual({ service_ids: ['retirement'], purpose: 'status' });
    expect(consent.headers.get('X-CSRF-Token')).toBe('csrf-private');
    expect(calls.filter(c => c.url === '/api/my-services')).toHaveLength(1);
    expect(screen.getByRole('heading', { name: 'Needs attention' })).toBeVisible();
  });
  it('edits a public bundle without granting anything and handles an empty selection', async () => {
    const { user, calls } = await start();
    await user.click(screen.getByText('Why am I seeing this bundle?'));
    expect(screen.getByText(/same public recommendations for everyone/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Use selected recommendations' })).toBeDisabled();
    await user.click(screen.getByRole('checkbox', { name: 'Recommend Retirement Services Demo' }));
    await user.click(screen.getByRole('button', { name: 'Use selected recommendations' }));
    expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Select Health Coverage Demo' })).not.toBeChecked();
    expect(calls.some(c => c.url === '/api/consents' || c.url === '/api/my-services')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Deactivate bundle' }));
    expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
  });
});

describe('CAX dashboard and transaction safety', () => {
  it('recovers an unknown request with the same logical key and blocks duplicate submission', async () => {
    let attempts = 0;
    let finish: ((result: Response) => void) | undefined;
    const { user, calls } = await start({ handle: c => {
      if (c.url.endsWith('/requests')) {
        attempts++;
        if (attempts === 1) return Promise.reject(new TypeError('Connection lost'));
        return new Promise<Response>(resolve => { finish = resolve; });
      }
    } });
    await connect(user);
    await user.click(screen.getByRole('button', { name: 'Request access to Retirement Services Demo' }));
    expect(screen.getByRole('dialog')).toHaveTextContent('Retirement Services Demo');
    expect(calls.filter(c => c.url.endsWith('/requests'))).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Confirm request access' }));
    await screen.findByText(/outcome is unknown/);
    await user.dblClick(screen.getByRole('button', { name: 'Retry same request for Retirement Services Demo' }));
    await waitFor(() => expect(finish).toBeDefined());
    finish!(response(request()));
    await screen.findByText('Request pending');
    const requests = calls.filter(c => c.url.endsWith('/requests'));
    expect(requests).toHaveLength(2);
    expect(requests[0].headers.get('Idempotency-Key')).toHaveLength(36);
    expect(requests[1].headers.get('Idempotency-Key')).toBe(requests[0].headers.get('Idempotency-Key'));
    expect(requests[0].body).toEqual({ confirmed: true, purpose: 'request_access' });
    expect(requests[0].headers.get('X-CSRF-Token')).toBe('csrf-private');
    await user.click(screen.getByRole('button', { name: 'Check request for Retirement Services Demo' }));
    await waitFor(() => expect(calls.some(c => c.method === 'GET' && c.url.includes('/requests/'))).toBe(true));
    await user.click(screen.getByRole('button', { name: 'Cancel request for Retirement Services Demo' }));
    await screen.findByText('Request cancelled');
    expect(calls.find(c => c.method === 'DELETE' && c.url.includes('/requests/'))?.headers.get('X-CSRF-Token')).toBe('csrf-private');
  });
  it('leads with attention items and offers an inline retry when status refresh fails', async () => {
    let failRefresh = false;
    const { user, calls } = await start({
      statuses: [status('retirement', 'active', 'allow', ['launch']), status('health', 'unavailable', 'indeterminate', [])],
      handle: call => call.url === '/api/my-services' && failRefresh ? response({}, 503) : undefined,
    });
    await connect(user, ['Retirement Services Demo', 'Health Coverage Demo']);
    const dashboard = within(screen.getByRole('region', { name: 'My Services' }));
    expect(dashboard.getAllByRole('heading', { level: 2 }).map(heading => heading.textContent))
      .toEqual(['Needs attention', 'Ready to use']);
    const health = within(dashboard.getByRole('article', { name: 'Health Coverage Demo' }));
    failRefresh = true;
    await user.click(health.getByRole('button', { name: 'Refresh all connected statuses' }));
    expect(await dashboard.findByRole('alert')).toHaveTextContent('Could not refresh service statuses');
    failRefresh = false;
    await user.click(dashboard.getByRole('button', { name: 'Retry status refresh' }));
    await waitFor(() => expect(dashboard.queryByRole('alert')).not.toBeInTheDocument());
    expect(calls.filter(call => call.url === '/api/my-services')).toHaveLength(3);
    expect(calls.filter(call => call.method === 'POST' && call.url.endsWith('/launch'))).toHaveLength(0);
  });

  it('masks private tiles, filters services, switches list view, and refreshes manually', async () => {
    const { user, calls } = await start({ statuses: [status('retirement', 'active', 'allow', ['launch']), status('health', 'unavailable', 'indeterminate', [])] });
    await connect(user, ['Retirement Services Demo', 'Health Coverage Demo']);
    expect(screen.getByRole('heading', { name: 'Ready to use' })).toBeVisible();
    expect(screen.getByText('Service unavailable')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Hide private details' }));
    expect(screen.queryByText('Service unavailable')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Open Retirement Services Demo' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Show private details' }));
    await user.selectOptions(screen.getByLabelText('Filter services'), 'ready');
    expect(screen.queryByText('Service unavailable')).not.toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText('Filter services'), 'all');
    await user.click(screen.getByRole('button', { name: 'List view' }));
    expect(screen.getByRole('button', { name: 'Card view' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Refresh statuses' }));
    await waitFor(() => expect(calls.filter(c => c.url === '/api/my-services')).toHaveLength(2));
  });
  it('ignores a late dashboard response after withdrawal and keeps the other service usable', async () => {
    let finish: ((result: Response) => void) | undefined;
    let reads = 0;
    const { user } = await start({ statuses: [status(), status('health', 'active', 'allow', ['launch'])], handle: c => {
      if (c.url === '/api/my-services' && ++reads === 2) return new Promise<Response>(resolve => { finish = resolve; });
    } });
    await connect(user, ['Retirement Services Demo', 'Health Coverage Demo']);
    await user.click(screen.getByRole('button', { name: 'Refresh statuses' }));
    await user.click(screen.getByRole('button', { name: 'Disconnect Retirement Services Demo' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument());
    finish!(response({ statuses: [status('retirement', 'active', 'allow', ['launch']), status('health', 'active', 'allow', ['launch'])] }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Refresh statuses' })).toBeEnabled());
    expect(screen.queryByRole('button', { name: 'Open Retirement Services Demo' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open Health Coverage Demo' })).toBeVisible();
    await user.click(screen.getByText('Session and privacy details'));
    expect(screen.getByText(/Your agency account, grants, and requests stay with the agency/)).toBeVisible();
  });
  it('clears private state after unauthorized refresh while the catalog remains available', async () => {
    let reads = 0;
    const { user } = await start({ handle: c => c.url === '/api/my-services' && ++reads === 2 ? response({ code: 'expired', message: 'Expired' }, 401) : undefined });
    await connect(user);
    await user.click(screen.getByRole('button', { name: 'Refresh statuses' }));
    await screen.findByRole('link', { name: 'Sign in with ID.me sandbox' });
    expect(screen.getByRole('alert')).toHaveTextContent(/session ended/);
    expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
    expect(screen.getByRole('heading', { name: 'Explore services' })).toBeVisible();
  });
  it('does not launch until a separate confirmation and rejects an unapproved destination', async () => {
    const { user, calls } = await start({ statuses: [status('retirement', 'active', 'allow', ['launch'])], handle: c => c.url.endsWith('/launch') ? response({ url: 'https://evil.test/launch/x' }) : undefined });
    await connect(user);
    await user.click(screen.getByRole('button', { name: 'Open Retirement Services Demo' }));
    expect(screen.getByRole('dialog')).toHaveTextContent('launch');
    expect(calls.some(c => c.url.endsWith('/launch'))).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Go back' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Open Retirement Services Demo' }));
    await user.click(screen.getByRole('button', { name: 'Confirm launch' }));
    await screen.findByRole('alert');
    expect(calls.find(c => c.url.endsWith('/launch'))?.body).toEqual({ confirmed: true, purpose: 'launch' });
    expect(screen.getByRole('alert')).toHaveTextContent(/could not be completed/);
  });
  it('signs out with CSRF and clears transient selections and request information', async () => {
    const { user, calls } = await start();
    await connect(user);
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    await screen.findByRole('link', { name: 'Sign in with ID.me sandbox' });
    expect(calls.find(c => c.url === '/api/logout')?.headers.get('X-CSRF-Token')).toBe('csrf-private');
    expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
  });
});

describe('recovery and lifecycle boundaries', () => {
  it('keeps Explore usable if the session service fails and allows retrying an empty/error catalog', async () => {
    let catalogs = 0;
    const { user } = await start({ handle: c => {
      if (c.url === '/api/session') return response({ code: 'down', message: 'Unavailable' }, 503);
      if (c.url === '/api/catalog') return ++catalogs === 1 ? response({ code: 'down', message: 'Unavailable' }, 503) : response({ services: [], bundles: [] });
    } });
    expect(screen.getByRole('link', { name: 'Sign in' })).toHaveAttribute('href', '/auth/login');
    await user.click(screen.getByRole('button', { name: 'Try catalog again' }));
    expect(await screen.findByText('No demo services are available right now.')).toBeVisible();
  });
  it('rediscovers a pending agency request only after a new explicit connection', async () => {
    const { user, calls } = await start({ statuses: [{ ...status('retirement', 'pending', 'action_required', ['cancel_request']), request_ref: 'request-one' }] });
    expect(calls.some(c => c.url.includes('/requests/'))).toBe(false);
    await connect(user);
    expect(screen.getByRole('heading', { name: 'In progress' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Check request for Retirement Services Demo' }));
    await screen.findByText('Request pending');
    await user.click(screen.getByText('Why am I seeing this status?'));
    expect(screen.getByText(/The agency has not granted access/)).toBeVisible();
  });
  it('clears state on session deadline without submitting another transaction', async () => {
    let expiry = '';
    const { user, calls } = await start({ handle: c => {
      if (c.url === '/api/session') { expiry = new Date(Date.now() + 100).toISOString(); return response({ authenticated: true, csrf_token: 'csrf-private', expires_at: expiry }); }
    } });
    await user.click(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' }));
    await screen.findByRole('link', { name: 'Sign in with ID.me sandbox' });
    expect(screen.getByRole('alert')).toHaveTextContent(/session ended/);
    expect(calls.some(c => c.url === '/api/consents' || c.url === '/api/my-services')).toBe(false);
    expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
  });
  it('closes an abandoned confirmation without sending an agency request', async () => {
    const { user, calls } = await start();
    await connect(user);
    await user.click(screen.getByRole('button', { name: 'Request access to Retirement Services Demo' }));
    const dialog = screen.getByRole('dialog');
    expect(screen.getByRole('button', { name: 'Go back' })).toHaveFocus();
    dialog.dispatchEvent(new Event('cancel', { cancelable: true, bubbles: true }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(calls.some(c => c.url.endsWith('/requests'))).toBe(false);
    expect(screen.getByRole('button', { name: 'Request access to Retirement Services Demo' })).toHaveFocus();
  });
  it('shows a missing connected status as unavailable and offers withdrawal', async () => {
    const { user } = await start({ statuses: [] });
    await connect(user);
    expect(screen.getByText('Service unavailable')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Refresh statuses' })).toBeEnabled();
  });
  it('does not restore a withdrawn response if the same service is connected again', async () => {
    let finish: ((result: Response) => void) | undefined;
    let reads = 0;
    const { user } = await start({ handle: c => c.url === '/api/my-services' && ++reads === 2 ? new Promise<Response>(resolve => { finish = resolve; }) : undefined });
    await connect(user);
    await user.click(screen.getByRole('button', { name: 'Refresh statuses' }));
    await user.click(screen.getByRole('button', { name: 'Disconnect Retirement Services Demo' }));
    await connect(user);
    finish!(response({ statuses: [status('retirement', 'active', 'allow', ['launch'])] }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Refresh statuses' })).toBeEnabled());
    expect(screen.queryByRole('button', { name: 'Open Retirement Services Demo' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Request access to Retirement Services Demo' })).toBeVisible();
  });
  it('stops bundle-connected services on deactivation and leaves independent consent usable', async () => {
    const { user, calls } = await start({ statuses: [status(), status('health', 'active', 'allow', ['launch'])] });
    await connect(user, ['Health Coverage Demo']);
    await user.click(screen.getByRole('checkbox', { name: 'Recommend Retirement Services Demo' }));
    await user.click(screen.getByRole('button', { name: 'Use selected recommendations' }));
    await user.click(screen.getByRole('button', { name: 'Allow selected status checks' }));
    await screen.findByRole('button', { name: 'Disconnect Retirement Services Demo' });
    await user.click(screen.getByRole('button', { name: 'Deactivate bundle' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument());
    expect(calls.filter(c => c.url === '/api/selections' && c.method === 'PUT').at(-1)?.body).toMatchObject({bundles:{},manual_service_ids:['health']});
    expect(screen.getByRole('button', { name: 'Open Health Coverage Demo' })).toBeVisible();
  });
});

it('keeps a failed disconnect visibly recoverable and prevents implicit reconnection', async () => {
  let deletes = 0;
  const { user } = await start({ handle: c => c.url === '/api/consents/retirement' && ++deletes === 1 ? response({ code: 'down', message: 'Down' }, 503) : undefined });
  await connect(user);
  await user.click(screen.getByRole('button', { name: 'Disconnect Retirement Services Demo' }));
  const retry = await screen.findByRole('button', { name: 'Retry disconnect for Retirement Services Demo' });
  expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).toBeDisabled();
  await user.click(retry);
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Retry disconnect for Retirement Services Demo' })).not.toBeInTheDocument());
  expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).toBeEnabled();
});

it('hides selection and bundle preferences as well as private statuses when privacy masking is enabled', async () => {
  const { user } = await start();
  await connect(user);
  await user.click(screen.getByRole('checkbox', { name: 'Select Health Coverage Demo' }));
  await user.click(screen.getByRole('button', { name: 'Hide private details' }));
  expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  expect(screen.queryByText('Connected for this session')).not.toBeInTheDocument();
  expect(screen.queryByText('Selected: Health Coverage Demo')).not.toBeInTheDocument();
  await user.click(screen.getByRole('button', { name: 'Show private details' }));
  expect(screen.getByRole('checkbox', { name: 'Select Health Coverage Demo' })).toBeChecked();
});

it('replaces an active tile after a fresh launch denial and keeps agency support available', async () => {
  const { user } = await start({ statuses: [status('retirement', 'active', 'allow', ['launch'])], handle: c => c.url.endsWith('/launch') ? response({ code: 'denied', message: 'Revoked by agency' }, 403) : undefined });
  await connect(user);
  await user.click(screen.getByRole('button', { name: 'Open Retirement Services Demo' }));
  await user.click(screen.getByRole('button', { name: 'Confirm launch' }));
  await screen.findByRole('alert');
  expect(screen.queryByRole('button', { name: 'Open Retirement Services Demo' })).not.toBeInTheDocument();
  expect(screen.getByText('Access not allowed')).toBeVisible();
  expect(screen.getByRole('link', { name: 'Agency support for Retirement Services Demo' })).toBeVisible();
});

it('restores public selection controls after signing out with privacy details hidden', async () => {
  const { user } = await start();
  await connect(user);
  await user.click(screen.getByRole('button', { name: 'Hide private details' }));
  await user.click(screen.getByRole('button', { name: 'Sign out' }));
  await screen.findByRole('link', { name: 'Sign in with ID.me sandbox' });
  expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
});

it('hides private details immediately while logout is pending and offers a failed logout retry', async () => {
  let finish: ((value: Response) => void) | undefined;
  let attempts = 0;
  const { user, calls } = await start({ handle: c => c.url === '/api/logout' && ++attempts === 1 ? new Promise<Response>(resolve => { finish = resolve; }) : undefined });
  await connect(user);
  await user.click(screen.getByRole('button', { name: 'Sign out' }));
  expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument();
  finish!(response({ code: 'down', message: 'Down' }, 503));
  await screen.findByRole('button', { name: 'Retry sign-out' });
  expect(screen.getByRole('alert')).toHaveTextContent(/could not be confirmed/);
  await user.click(screen.getByRole('button', { name: 'Retry sign-out' }));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Retry sign-out' })).not.toBeInTheDocument());
  expect(calls.filter(c => c.url === '/api/logout')).toHaveLength(2);
  expect(calls.filter(c => c.url === '/api/logout').every(c => c.headers.get('X-CSRF-Token') === 'csrf-private')).toBe(true);
});

it('withdraws a removed bundle connection and requires consent for its replacement', async () => {
  const { user, calls } = await start({ statuses: [status(), status('health', 'active', 'allow', ['launch'])] });
  await user.click(screen.getByRole('checkbox', { name: 'Recommend Retirement Services Demo' }));
  await user.click(screen.getByRole('button', { name: 'Use selected recommendations' }));
  await user.click(screen.getByRole('button', { name: 'Allow selected status checks' }));
  await screen.findByRole('button', { name: 'Disconnect Retirement Services Demo' });
  await user.click(screen.getByRole('checkbox', { name: 'Recommend Retirement Services Demo' }));
  await user.click(screen.getByRole('checkbox', { name: 'Recommend Health Coverage Demo' }));
  const checks = calls.filter(c => c.url === '/api/my-services').length;
  await user.click(screen.getByRole('button', { name: 'Use selected recommendations' }));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument());
  expect(screen.getByRole('checkbox', { name: 'Select Health Coverage Demo' })).toBeChecked();
  expect(screen.queryByRole('button', { name: 'Open Health Coverage Demo' })).not.toBeInTheDocument();
  expect(calls.filter(c => c.url === '/api/my-services')).toHaveLength(checks);
});

it.each(['cancelled', 'denied', 'approved'] as const)('allows a confirmed fresh request after a prior %s result with a new key', async terminal => {
  const { user, calls } = await start({ handle: call => call.method === 'GET' && call.url.includes('/requests/') ? response(request(terminal)) : undefined });
  await connect(user);
  await user.click(screen.getByRole('button', { name: 'Request access to Retirement Services Demo' }));
  await user.click(screen.getByRole('button', { name: 'Confirm request access' }));
  await screen.findByText('Request pending');
  await user.click(screen.getByRole('button', { name: 'Check request for Retirement Services Demo' }));
  await screen.findByText('Request ' + terminal);
  await user.click(screen.getByRole('button', { name: 'Request access to Retirement Services Demo' }));
  expect(calls.filter(call => call.url.endsWith('/requests'))).toHaveLength(1);
  await user.click(screen.getByRole('button', { name: 'Confirm request access' }));
  await screen.findByText('Request pending');
  const submissions = calls.filter(call => call.url.endsWith('/requests'));
  expect(submissions).toHaveLength(2);
  expect(submissions[1].headers.get('Idempotency-Key')).not.toBe(submissions[0].headers.get('Idempotency-Key'));
});

async function startWithClock(options: Parameters<typeof fixture>[0] = {}) {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
  const api = fixture(options);
  await act(async () => { render(<App fetcher={api.fetcher} />); });
  return api;
}

async function connectWithClock(names = ['Retirement Services Demo']) {
  for (const name of names) await act(async () => { fireEvent.click(screen.getByRole('checkbox', { name: 'Select ' + name })); });
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Allow selected status checks' })); });
}

it('removes stale launch and request actions when status validity expires without polling', async () => {
  const validity = new Date(Date.now() + 1000).toISOString();
  const { calls } = await startWithClock({ statuses: [
    { ...status('retirement', 'active', 'allow', ['launch']), valid_until: validity },
    { ...status('health'), valid_until: validity },
  ] });
  await connectWithClock(['Retirement Services Demo', 'Health Coverage Demo']);
  expect(screen.getByRole('button', { name: 'Open Retirement Services Demo' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Request access to Health Coverage Demo' })).toBeVisible();
  const count = calls.length;
  await act(async () => { await vi.advanceTimersByTimeAsync(1001); });
  expect(screen.queryByRole('button', { name: 'Open Retirement Services Demo' })).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Request access to Health Coverage Demo' })).not.toBeInTheDocument();
  expect(screen.getAllByText('Status needs refresh')).toHaveLength(2);
  expect(screen.getByRole('status')).toHaveTextContent(/statuses expired/);
  expect(calls).toHaveLength(count);
});

it('clears private details after fifteen idle minutes without a network request', async () => {
  const { calls } = await startWithClock();
  await connectWithClock();
  const count = calls.length;
  await act(async () => { await vi.advanceTimersByTimeAsync(15 * 60 * 1000 + 1); });
  expect(screen.getByRole('link', { name: 'Sign in with ID.me sandbox' })).toBeVisible();
  expect(screen.getByRole('alert')).toHaveTextContent(/session ended/);
  expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument();
  expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
  expect(calls).toHaveLength(count);
});

it('renews the local idle deadline only when the person makes another server operation', async () => {
  const { calls } = await startWithClock();
  await connectWithClock();
  await act(async () => { await vi.advanceTimersByTimeAsync(14 * 60 * 1000); });
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Refresh statuses' })); });
  await act(async () => { await vi.advanceTimersByTimeAsync(2 * 60 * 1000); });
  expect(screen.getByRole('button', { name: 'Disconnect Retirement Services Demo' })).toBeVisible();
  expect(calls.filter(call => call.url === '/api/my-services')).toHaveLength(2);
  await act(async () => { await vi.advanceTimersByTimeAsync(13 * 60 * 1000 + 1); });
  expect(screen.getByRole('link', { name: 'Sign in with ID.me sandbox' })).toBeVisible();
  expect(calls.filter(call => call.url === '/api/my-services')).toHaveLength(2);
});

it.each([
  ['cancelled', 'Sign-in was cancelled. You can try again or keep exploring services.'],
  ['provider-private-value', 'Sign-in could not be completed. Try again when you are ready.'],
])('moves focus to safe Login.gov recovery for %s', async (value, message) => {
  window.history.replaceState(null, '', '/?auth_error=' + value);
  try {
    await start({ authenticated: false, services: { ...catalog, authentication_provider: 'logingov' } });
    const recovery = screen.getByRole('alert');
    expect(recovery).toHaveTextContent(message);
    expect(recovery).toHaveFocus();
    expect(window.location.search).toBe('');
    expect(screen.queryByText('provider-private-value')).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Sign in with Login.gov' })).toBeVisible();
  } finally {
    window.history.replaceState(null, '', '/');
  }
});

it('focuses My Services on an authenticated Login.gov return', async () => {
  window.history.replaceState(null, '', '/my-services');
  try {
    await start({ services: { ...catalog, authentication_provider: 'logingov' } });
    await waitFor(() => expect(screen.getByRole('heading', { name: 'My Services' })).toHaveFocus());
  } finally {
    window.history.replaceState(null, '', '/');
  }
});

it('shows what Login.gov basic sign-in can satisfy for each advertised service action', async () => {
  const services: Schema['Catalog'] = {
    ...catalog, authentication_provider: 'logingov',
    services: [
      { ...catalog.services[0], assurance_hint: 'stronger_required',
        action_requirements: [
          { action: 'view_status', assurance_hint: 'auth_only_sufficient', display: 'Fixture status policy', prerequisites: [] },
          { action: 'launch', assurance_hint: 'stronger_required', display: 'Fixture launch policy', prerequisites: [] },
        ] },
      catalog.services[1],
    ],
  };
  await start({ authenticated: false, services });
  const retirement = screen.getByRole('heading', { name: /^Retirement Services Demo$/ }).closest('article')!;
  await userEvent.click(within(retirement).getByText('Login.gov requirements by action'));
  expect(within(retirement).getByText('Check status: Login.gov basic sign-in meets this requirement.')).toBeVisible();
  expect(within(retirement).getByText('Open service: This action requires stronger verification.')).toBeVisible();
  const health = screen.getByRole('heading', { name: /^Health Coverage Demo$/ }).closest('article')!;
  expect(within(health).getByText('Login.gov compatibility is unknown.')).toBeVisible();
  expect(within(health).queryByText(/basic sign-in meets/)).not.toBeInTheDocument();
});

it('uses the configured Login.gov sign-in label and keeps identity out of browser requests', async () => {
  const { calls } = await start({ authenticated: false, services: { ...catalog, authentication_provider: 'logingov' } as Schema['Catalog'] });
  expect(await screen.findByRole('link', { name: 'Sign in with Login.gov' })).toHaveAttribute('href', '/auth/login');
  expect(screen.queryByRole('link', { name: 'Sign in with ID.me sandbox' })).not.toBeInTheDocument();
  expect(calls.map(call => call.url).sort()).toEqual(['/api/catalog', '/api/session']);
});


describe('independent persona bundles', () => {
  const studentCatalog: Schema['Catalog'] = {
    services: [...catalog.services,
      { ...catalog.services[0], id: 'fafsa', name: 'FAFSA Application Demo', agency: 'agency-c', description: 'Synthetic student aid application status.' },
      { ...catalog.services[0], id: 'irs-tax', name: 'IRS Tax Records Demo', agency: 'agency-d', description: 'Synthetic student tax records.' }],
    bundles: [...catalog.bundles, { id: 'college-student-demo', version: '1', name: 'College Student Demo', description: 'Explore simulated student aid and tax records.', service_ids: ['fafsa', 'irs-tax'] }],
  };
  it('keeps persona selections and deactivation separate and requires explicit consent', async () => {
    const { user, calls } = await start({ services: studentCatalog, statuses: [status(), status('fafsa'), status('irs-tax')] });
    const retirement = within(screen.getByRole('article', { name: 'Retirement Planning Demo' }));
    const college = within(screen.getByRole('article', { name: 'College Student Demo' }));
    expect(screen.getAllByRole('checkbox').every(box => !(box as HTMLInputElement).checked)).toBe(true);
    await user.click(retirement.getByRole('checkbox', { name: 'Recommend Retirement Services Demo' }));
    expect(college.getByRole('button', { name: 'Use selected recommendations' })).toBeDisabled();
    await user.click(retirement.getByRole('button', { name: 'Use selected recommendations' }));
    await user.click(college.getByRole('checkbox', { name: 'Recommend FAFSA Application Demo' }));
    await user.click(college.getByRole('checkbox', { name: 'Recommend IRS Tax Records Demo' }));
    await user.click(college.getByRole('button', { name: 'Use selected recommendations' }));
    for (const name of ['Retirement Services Demo','FAFSA Application Demo','IRS Tax Records Demo']) expect(screen.getByRole('checkbox', { name: 'Select '+name })).toBeChecked();
    expect(calls.some(c => c.url === '/api/consents' || c.url === '/api/my-services')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Allow selected status checks' }));
    await screen.findByRole('button', { name: 'Disconnect FAFSA Application Demo' });
    await user.click(college.getByRole('button', { name: 'Deactivate bundle' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Disconnect FAFSA Application Demo' })).not.toBeInTheDocument());
    expect(screen.getByRole('button', { name: 'Disconnect Retirement Services Demo' })).toBeVisible();
    expect(calls.some(c => c.url === '/api/consents/retirement')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(screen.getAllByRole('checkbox').every(box => !(box as HTMLInputElement).checked)).toBe(true);
  });
  it('preserves manual and shared connections when a bundle is deactivated', async () => {
    const shared = { ...studentCatalog, bundles: [catalog.bundles[0], { ...studentCatalog.bundles[1], service_ids: ['retirement', 'fafsa'] }] };
    const { user, calls } = await start({ services: shared, statuses: [status(), status('fafsa')] });
    await connect(user, ['FAFSA Application Demo']);
    const retirement = within(screen.getByRole('article', { name: 'Retirement Planning Demo' }));
    const college = within(screen.getByRole('article', { name: 'College Student Demo' }));
    await user.click(retirement.getByRole('checkbox', { name: 'Recommend Retirement Services Demo' }));
    await user.click(retirement.getByRole('button', { name: 'Use selected recommendations' }));
    await user.click(screen.getByRole('button', { name: 'Allow selected status checks' }));
    await screen.findByRole('button', { name: 'Disconnect Retirement Services Demo' });
    for (const name of ['Retirement Services Demo','FAFSA Application Demo']) await user.click(college.getByRole('checkbox', { name: 'Recommend '+name }));
    await user.click(college.getByRole('button', { name: 'Use selected recommendations' }));
    await user.click(retirement.getByRole('button', { name: 'Deactivate bundle' }));
    expect(screen.getByRole('button', { name: 'Disconnect Retirement Services Demo' })).toBeVisible();
    await user.click(college.getByRole('button', { name: 'Deactivate bundle' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Disconnect Retirement Services Demo' })).not.toBeInTheDocument());
    expect(screen.getByRole('button', { name: 'Disconnect FAFSA Application Demo' })).toBeVisible();
    expect(calls.some(c => c.url === '/api/consents/fafsa')).toBe(false);
  });
});

it('shows an agency information action from a versioned owned request', async () => {
 const services: Schema['Catalog']={...catalog,services:catalog.services.map(s=>s.id==='retirement'?{...s,allowed_actions:[...s.allowed_actions,'information_handoff']}:s)};
 const pending={...status('retirement','pending','action_required',['cancel_request']),request_ref:'request-one'};
 const {user,calls}=await start({services,statuses:[pending],handle:c=>c.url==='/api/v2/services/retirement/requests/request-one'?response({id:'request-one',state:'information_required',version:2,prompt_version:1}):undefined});
 await connect(user); await user.click(screen.getByRole('button',{name:'Check request for Retirement Services Demo'}));
 const attention = within(await screen.findByRole('region', { name: 'Needs attention' }));
 expect(attention.getByRole('button', { name: 'Respond at Retirement Services Demo' })).toBeVisible();
 expect(calls.some(c=>c.url==='/api/v2/services/retirement/requests/request-one')).toBe(true);
});

it('retries an unknown versioned cancellation with its original version and key', async () => {
 const services: Schema['Catalog']={...catalog,services:catalog.services.map(s=>s.id==='retirement'?{...s,allowed_actions:[...s.allowed_actions,'information_handoff']}:s)};
 const pending={...status('retirement','pending','action_required',['cancel_request']),request_ref:'request-one'}; let deletes=0;
 const {user,calls}=await start({services,statuses:[pending],handle:c=>{
  if(c.url==='/api/v2/services/retirement/requests/request-one' && c.method==='GET') return response({id:'request-one',state:deletes?'cancelled':'information_required',version:deletes?3:2,prompt_version:1});
  if(c.url==='/api/v2/services/retirement/requests/request-one' && c.method==='DELETE') { deletes++; return deletes===1 ? response({code:'unavailable',message:'unknown'},503) : response({id:'request-one',state:'cancelled',version:3,prompt_version:1}); }
 }});
 await connect(user); await user.click(screen.getByRole('button',{name:'Cancel request for Retirement Services Demo'}));
 await waitFor(()=>expect(deletes).toBe(1)); await user.click(screen.getByRole('button',{name:'Cancel request for Retirement Services Demo'})); await waitFor(()=>expect(deletes).toBe(2));
 const mutations=calls.filter(c=>c.url==='/api/v2/services/retirement/requests/request-one' && c.method==='DELETE');
 expect(mutations[1].body).toEqual(mutations[0].body); expect(mutations[1].headers.get('Idempotency-Key')).toBe(mutations[0].headers.get('Idempotency-Key'));
});

it('reviews each bundle with selected count and service-specific consent boundaries', async () => {
  const enriched = {...catalog, services: catalog.services.map(service=>({...service,purpose:'Purpose for '+service.id}))};
  const {user,calls}=await start({services:enriched});
  const bundle=within(screen.getByRole('article',{name:'Retirement Planning Demo'}));
  await user.click(bundle.getByRole('checkbox',{name:'Recommend Retirement Services Demo'}));
  expect(bundle.getByText('Selected: 1 of 2')).toBeVisible();
  await user.click(bundle.getByText('Permission details for Retirement Services Demo'));
  expect(bundle.getByText('Purpose for retirement')).toBeVisible();
  expect(bundle.getAllByText('What CAX receives')).toHaveLength(2);
  expect(bundle.getAllByText(/This session only/)).toHaveLength(2);
  expect(bundle.getAllByText(/Agency-owned accounts and decisions/)).toHaveLength(2);
  expect(calls.filter(c=>c.method!=='GET')).toHaveLength(0);
});

it('retains a manual selection made before an overlapping bundle is applied', async()=>{
 const {user,calls}=await start();
 await user.click(screen.getByRole('checkbox',{name:'Select Retirement Services Demo'}));
 await user.click(screen.getByRole('checkbox',{name:'Recommend Retirement Services Demo'}));
 await user.click(screen.getByRole('button',{name:'Use selected recommendations'}));
 await user.click(screen.getByRole('button',{name:'Allow selected status checks'}));
 await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'});
 await user.click(screen.getByRole('button',{name:'Deactivate bundle'}));
 expect(screen.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();
 expect(calls.filter(c=>c.method==='DELETE')).toHaveLength(0);
});

it('restores session bundle and manual ownership without renewing consent',async()=>{
 const services={...catalog,bundles:[...catalog.bundles,{...catalog.bundles[0],id:'overlap',name:'Overlapping bundle'}]};
 const {user,calls}=await start({services,statuses:[status(),status('health')],selections:{revision:4,bundles:{planning:['retirement'],overlap:['retirement']},manual_service_ids:['health'],connected_service_ids:['retirement','health'],pending_withdrawals:[],pending_activations:[],pending_request_services:[]}});
 await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'});
 await user.click(within(screen.getByRole('article',{name:'Retirement Planning Demo'})).getByRole('button',{name:'Deactivate bundle'}));
 expect(screen.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();
 await user.click(within(screen.getByRole('article',{name:'Overlapping bundle'})).getByRole('button',{name:'Deactivate bundle'}));
 await waitFor(()=>expect(screen.queryByRole('button',{name:'Disconnect Retirement Services Demo'})).not.toBeInTheDocument());
 expect(screen.getByRole('button',{name:'Disconnect Health Coverage Demo'})).toBeVisible();
 expect(calls.some(c=>c.url==='/api/consents')).toBe(false);
});

it('recovers partial bundle retirement from the server snapshot without hiding the retry',async()=>{
 let failed=false;
 const initial:Schema['SelectionState']={revision:7,bundles:{planning:['retirement']},manual_service_ids:['health'],connected_service_ids:['retirement','health'],pending_withdrawals:[],pending_activations:[],pending_request_services:[]};
 const {user}=await start({selections:initial,statuses:[status(),status('health')],handle:c=>{
  if(c.url==='/api/selections'&&c.method==='PUT'){failed=true;return response({code:'unavailable'},503);}
  if(c.url==='/api/selections'&&failed)return response({...initial,revision:8,bundles:{},connected_service_ids:['health'],pending_withdrawals:['retirement']});
 }});
 await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'});
 await user.click(screen.getByRole('button',{name:'Deactivate bundle'}));
 expect(await screen.findByRole('button',{name:'Retry disconnect for Retirement Services Demo'})).toBeVisible();
 expect(screen.queryByRole('button',{name:'Disconnect Retirement Services Demo'})).not.toBeInTheDocument();
 expect(screen.getByRole('button',{name:'Disconnect Health Coverage Demo'})).toBeVisible();
 expect(screen.getByRole('checkbox',{name:'Select Retirement Services Demo'})).toBeDisabled();
});

it('keeps B cancellation retry key and version when A with the same opaque request reference is withdrawn',async()=>{
 const services={...catalog,services:catalog.services.map(s=>({...s,allowed_actions:[...s.allowed_actions,'information_handoff']}))};
 let attempts=0;
 const {user,calls}=await start({services,statuses:[{...status('retirement','pending'),request_ref:'shared-reference'},{...status('health','pending'),request_ref:'shared-reference'}],handle:c=>{
  if(c.url==='/api/v2/services/health/requests/shared-reference'){
   if(c.method==='DELETE'){if(++attempts===1)return response({code:'unknown'},503);return response({id:'shared-reference',state:'cancelled',version:3,prompt_version:0});}
   return response({id:'shared-reference',state:'pending',version:attempts?4:2,prompt_version:0});
  }
 }});
 await connect(user,['Retirement Services Demo','Health Coverage Demo']);
 await user.click(screen.getByRole('button',{name:'Cancel request for Health Coverage Demo'}));
 await screen.findByRole('alert');
 await user.click(screen.getByRole('button',{name:'Disconnect Retirement Services Demo'}));
 await user.click(screen.getByRole('button',{name:'Cancel request for Health Coverage Demo'}));
 await screen.findByText('Request cancelled');
 const attemptsMade=calls.filter(c=>c.method==='DELETE'&&c.url.includes('/requests/'));
 expect(attemptsMade).toHaveLength(2);expect(attemptsMade[1].headers.get('Idempotency-Key')).toBe(attemptsMade[0].headers.get('Idempotency-Key'));expect(attemptsMade[1].body).toEqual({expected_version:2});
});

it('restores an unknown request retry after reload without activating an unconsented choice',async()=>{
 const {user,calls}=await start({selections:{revision:3,bundles:{planning:['retirement','health']},manual_service_ids:[],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:['health'],pending_request_services:['retirement']}});
 await screen.findByRole('button',{name:'Retry same request for Retirement Services Demo'});
 expect(screen.queryByRole('button',{name:'Disconnect Health Coverage Demo'})).not.toBeInTheDocument();
 expect(calls.some(c=>c.url==='/api/consents')).toBe(false);
 await user.click(screen.getByRole('button',{name:'Retry same request for Retirement Services Demo'}));await screen.findByText('Request pending');
});

it('shows a manual selection immediately while its ephemeral save is pending',async()=>{
 let finish:((response:Response)=>void)|undefined;
 const {user}=await start({handle:c=>c.url==='/api/selections'&&c.method==='PUT'?new Promise<Response>(resolve=>{finish=resolve;}):undefined});
 const checkbox=screen.getByRole('checkbox',{name:'Select Retirement Services Demo'});await user.click(checkbox);expect(checkbox).toBeChecked();expect(screen.getByRole('button',{name:'Allow selected status checks'})).toBeDisabled();
 await act(async()=>finish!(response({revision:1,bundles:{},manual_service_ids:['retirement'],connected_service_ids:[],pending_withdrawals:[],pending_activations:[],pending_request_services:[]})));
 expect(checkbox).toBeChecked();
});

it('retains an unknown creation retry through terminal status reads until its original operation resolves',async()=>{
 let attempts=0;const services={...catalog,services:catalog.services.map(s=>({...s,allowed_actions:[...s.allowed_actions,'information_handoff']}))};
 const {user,calls}=await start({services,statuses:[{...status(),request_ref:'request-one'}],handle:c=>{
  if(c.url==='/api/services/retirement/requests'){if(++attempts===1)return response({code:'unknown'},503);return response(request('denied'));}
  if(c.url==='/api/v2/services/retirement/requests/request-one')return response({id:'request-one',state:'denied',version:2,prompt_version:0});
 }});
 await connect(user);await user.click(screen.getByRole('button',{name:'Request access to Retirement Services Demo'}));await user.click(screen.getByRole('button',{name:'Confirm request access'}));await screen.findByRole('button',{name:'Retry same request for Retirement Services Demo'});
 await user.click(screen.getByRole('button',{name:'Check request for Retirement Services Demo'}));await screen.findByText('Request denied');
 expect(screen.getByRole('button',{name:'Retry same request for Retirement Services Demo'})).toBeVisible();
 await user.click(screen.getByRole('button',{name:'Retry same request for Retirement Services Demo'}));
 await user.click(await screen.findByRole('button',{name:'Request access to Retirement Services Demo'}));await user.click(screen.getByRole('button',{name:'Confirm request access'}));
 const creates=calls.filter(c=>c.url==='/api/services/retirement/requests');expect(creates).toHaveLength(3);expect(creates[0].headers.get('Idempotency-Key')).toBe(creates[1].headers.get('Idempotency-Key'));expect(creates[2].headers.get('Idempotency-Key')).not.toBe(creates[1].headers.get('Idempotency-Key'));
});

it('rejects out-of-order withdrawal snapshots and never moves selection revision backwards',async()=>{
 let reads=0;let oldSnapshot:((value:Response)=>void)|undefined;
 const initial:Schema['SelectionState']={revision:3,bundles:{},manual_service_ids:['retirement','health'],connected_service_ids:['retirement','health'],pending_activations:[],pending_withdrawals:[],pending_request_services:[]};
 const {user,calls}=await start({selections:initial,statuses:[status(),status('health')],handle:c=>{
  if(c.url==='/api/selections'&&c.method==='GET'){
   reads++;if(reads===2)return new Promise<Response>(resolve=>{oldSnapshot=resolve;});if(reads===3)return response({...initial,revision:5,manual_service_ids:[],connected_service_ids:[]});
  }
 }});
 await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'});
 await user.click(screen.getByRole('button',{name:'Disconnect Retirement Services Demo'}));await waitFor(()=>expect(oldSnapshot).toBeDefined());
 await user.click(screen.getByRole('button',{name:'Disconnect Health Coverage Demo'}));await waitFor(()=>expect(reads).toBe(3));
 await act(async()=>oldSnapshot!(response({...initial,revision:4,manual_service_ids:['health'],connected_service_ids:['health']})));
 expect(screen.queryByRole('button',{name:'Disconnect Health Coverage Demo'})).not.toBeInTheDocument();
 expect(screen.getByRole('checkbox',{name:'Select Health Coverage Demo'})).not.toBeChecked();
 await user.click(screen.getByRole('checkbox',{name:'Select Retirement Services Demo'}));
 expect(calls.filter(c=>c.url==='/api/selections'&&c.method==='PUT').at(-1)?.body).toMatchObject({expected_revision:5});
});

it('masks a pending local withdrawal from a snapshot captured before its DELETE reaches the server',async()=>{
 let reads=0;let oldSnapshot:((value:Response)=>void)|undefined;let finishDelete:((value:Response)=>void)|undefined;
 const initial:Schema['SelectionState']={revision:3,bundles:{},manual_service_ids:['retirement','health'],connected_service_ids:['retirement','health'],pending_activations:[],pending_withdrawals:[],pending_request_services:[]};
 const {user}=await start({selections:initial,statuses:[status(),status('health')],handle:c=>{
  if(c.url==='/api/consents/health')return new Promise<Response>(resolve=>{finishDelete=resolve;});
  if(c.url==='/api/selections'&&c.method==='GET'){reads++;if(reads===2)return new Promise<Response>(resolve=>{oldSnapshot=resolve;});if(reads===3)return response({...initial,revision:5,manual_service_ids:[],connected_service_ids:[]});}
 }});
 await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'});
 await user.click(screen.getByRole('button',{name:'Disconnect Retirement Services Demo'}));await waitFor(()=>expect(oldSnapshot).toBeDefined());
 await user.click(screen.getByRole('button',{name:'Disconnect Health Coverage Demo'}));await waitFor(()=>expect(finishDelete).toBeDefined());
 await act(async()=>oldSnapshot!(response({...initial,revision:4,manual_service_ids:['health'],connected_service_ids:['health']})));
 expect(screen.queryByRole('button',{name:'Disconnect Health Coverage Demo'})).not.toBeInTheDocument();
 expect(screen.getByRole('button',{name:'Retry disconnect for Health Coverage Demo'})).toBeDisabled();
 await act(async()=>finishDelete!(response(undefined,204)));
 await waitFor(()=>expect(screen.queryByRole('button',{name:'Retry disconnect for Health Coverage Demo'})).not.toBeInTheDocument());
});

it('keeps the retry generation and alias key across a lost portal response after reload',async()=>{
 let attempts=0;const snapshot:Schema['SelectionState']={revision:7,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:[],pending_request_services:['retirement'],request_generations:{retirement:1}};
 const {user,calls}=await start({selections:snapshot,handle:c=>{if(c.url==='/api/services/retirement/requests'){if(++attempts===1){snapshot.request_generations={retirement:2};return response({code:'lost_response'},503);}return response(request());}}});
 await user.click(await screen.findByRole('button',{name:'Retry same request for Retirement Services Demo'}));await screen.findByRole('alert');
 await user.click(screen.getByRole('button',{name:'Retry same request for Retirement Services Demo'}));await screen.findByText('Request pending');
 const mutations=calls.filter(c=>c.url==='/api/services/retirement/requests');expect(mutations).toHaveLength(2);
 for(const call of mutations){expect(call.headers.get('X-CAX-Operation-Intent')).toBe('retry');expect(call.headers.get('X-CAX-Operation-Generation')).toBe('1');}
 expect(mutations[1].headers.get('Idempotency-Key')).toBe(mutations[0].headers.get('Idempotency-Key'));
});

it('ignores an old selection recovery after logout and clears pending withdrawal masks',async()=>{
 let reads=0;let finish:((value:Response)=>void)|undefined;
 const initial:Schema['SelectionState']={revision:3,bundles:{planning:['retirement']},manual_service_ids:[],connected_service_ids:['retirement'],pending_activations:[],pending_withdrawals:[],pending_request_services:[]};
 const {user}=await start({selections:initial,handle:c=>{if(c.url==='/api/selections'&&c.method==='GET'&&++reads===2)return new Promise<Response>(resolve=>{finish=resolve;});}});
 await user.click(await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'}));await waitFor(()=>expect(finish).toBeDefined());await user.click(screen.getByRole('button',{name:'Sign out'}));
 await act(async()=>finish!(response(initial)));
 expect(screen.queryByRole('button',{name:'Disconnect Retirement Services Demo'})).not.toBeInTheDocument();expect(screen.queryByRole('button',{name:'Retry disconnect for Retirement Services Demo'})).not.toBeInTheDocument();expect(screen.getByRole('checkbox',{name:'Select Retirement Services Demo'})).not.toBeChecked();
});

it('requires a new cancellation confirmation after resolving a lost conflict response',async()=>{
 const services:Schema['Catalog']={...catalog,services:catalog.services.map(s=>s.id==='retirement'?{...s,allowed_actions:[...s.allowed_actions,'information_handoff']}:s)};
 const pending={...status('retirement','pending','action_required',['cancel_request']),request_ref:'request-one'};
 const selections:Schema['SelectionState']={revision:2,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:[],pending_request_services:[],cancellation_generations:{retirement:1},cancellation_requests:{retirement:'request-one'}};
 let deletes=0;
 const {user,calls}=await start({services,statuses:[pending],selections,handle:c=>{
  if(c.url==='/api/v2/services/retirement/requests/request-one'&&c.method==='GET')return response({id:'request-one',state:'information_required',version:deletes?4:3,prompt_version:1});
  if(c.url==='/api/v2/services/retirement/requests/request-one'&&c.method==='DELETE'){deletes++;return deletes===1?response({code:'lost_response'},503):deletes===2?response({code:'conflict'},409):response({id:'request-one',state:'cancelled',version:5,prompt_version:1});}
 }});
 await user.click(await screen.findByRole('button',{name:'Cancel request for Retirement Services Demo'}));await screen.findByRole('alert');
 await user.click(screen.getByRole('button',{name:'Cancel request for Retirement Services Demo'}));
 const confirm=await screen.findByRole('button',{name:'Confirm cancellation of updated request for Retirement Services Demo'});
 expect(deletes).toBe(2);
 await user.click(confirm);await screen.findByText('Request cancelled');
 const mutations=calls.filter(c=>c.method==='DELETE');expect(mutations).toHaveLength(3);
 expect(mutations[0].headers.get('X-CAX-Operation-Intent')).toBe('retry');expect(mutations[1].headers.get('X-CAX-Operation-Intent')).toBe('retry');
 expect(mutations[1].headers.get('Idempotency-Key')).toBe(mutations[0].headers.get('Idempotency-Key'));expect(mutations[1].body).toEqual(mutations[0].body);
 expect(mutations[2].headers.get('X-CAX-Operation-Intent')).toBe('new');expect(mutations[2].headers.get('X-CAX-Operation-Generation')).toBe('1');expect(mutations[2].headers.get('Idempotency-Key')).not.toBe(mutations[1].headers.get('Idempotency-Key'));expect(mutations[2].body).toEqual({expected_version:4});
});

it.each([
 ['wait_for_activation','Wait for activation.'],
 ['request_access','A new approved request is required.'],
 ['contact_agency','Contact the agency about access changes.'],
] as const)('shows sanitized timed grant guidance %s',async(action,message)=>{
 const {user}=await start({statuses:[{...status('retirement','expired','deny',[]),grant_deadline:expires(),grant_next_action:action}]});await connect(user);
 expect(await screen.findByText(message)).toBeVisible();expect(screen.getByText(/Agency access deadline:/)).toBeVisible();expect(screen.queryByRole('button',{name:'Open Retirement Services Demo'})).not.toBeInTheDocument();
});

it('revalidates a restored page before showing connected services', async () => {
  const {user,calls}=await start(); await connect(user);
  fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));
  expect(screen.queryByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeNull();
  fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
  expect(await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();
  expect(calls.filter(c=>c.url==='/api/session')).toHaveLength(2);
  expect(calls.filter(c=>c.url==='/api/consents' && c.method==='POST')).toHaveLength(1);
});

it.each([
 ['unconnected','action_required','no_grant','Not connected at agency'],
 ['active','allow','current','Ready to use'],
 ['pending','action_required','pending','In progress'],
 ['action_required','action_required','information_required','Action required'],
 ['action_required','deny','request_denied','Request denied'],
 ['suspended','deny','suspended','Suspended'],
 ['expired','deny','expired','Expired'],
 ['unavailable','indeterminate','unavailable','Service unavailable'],
 ['active','assurance_required','assurance','Additional verification required'],
] as const)('renders %s / %s with source, freshness and agency support', async (state,effect,reason,label) => {
 const value={...status('retirement',state,effect,[]),reason_code:reason};
 const {user}=await start({statuses:[value]});await connect(user);
 const dashboard = screen.getByRole('region', { name: 'My Services' });
 const article = within(dashboard).getByRole('heading', { name: 'Retirement Services Demo', level: 3 }).closest('article')!;
 expect(within(article).getByText(label)).toBeVisible();
 expect(within(article).getByText('Retirement Agency Demo · Simulated service')).toBeVisible();
 expect(within(article).getByText(/Last checked:/)).toBeVisible();
 expect(within(article).getByRole('link',{name:'Agency support for Retirement Services Demo'})).toHaveAttribute('href','https://example.test/retirement/support');
});

it('does not restore a late initial session after history suspension', async () => {
 let finish!:(value:Response)=>void;
 const pending=new Promise<Response>(resolve=>{finish=resolve});
 const {fetcher}=fixture({handle:c=>c.url==='/api/session'?pending:undefined});
 render(<App fetcher={fetcher}/>);await screen.findByRole('heading',{name:'Explore services'});
 fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));
 await act(async()=>{finish(response({authenticated:true,csrf_token:'old-private-token',expires_at:expires()}));await pending;});
 expect(screen.queryByRole('button',{name:'Sign out'})).toBeNull();
});

it('clears a populated Login.gov dashboard before a persisted history restore', async () => {
  let authenticated = true;
  const { user, calls } = await start({
    services: { ...catalog, authentication_provider: 'logingov' },
    handle: call => call.url === '/api/session'
      ? response({ authenticated, csrf_token: authenticated ? 'csrf-fixture' : '', expires_at: expires() })
      : undefined,
  });
  await connect(user);
  await user.click(screen.getByRole('button', { name: 'Request access to Retirement Services Demo' }));
  await user.click(screen.getByRole('button', { name: 'Confirm request access' }));
  const cancel = { name: 'Cancel request for Retirement Services Demo' };
  expect(await screen.findByRole('button', cancel)).toBeVisible();

  fireEvent(window, new PageTransitionEvent('pagehide', { persisted: true }));
  expect(screen.queryByRole('button', cancel)).not.toBeInTheDocument();
  expect(screen.queryByText('Request pending')).not.toBeInTheDocument();
  authenticated = false;
  fireEvent(window, new PageTransitionEvent('pageshow', { persisted: true }));
  expect(await screen.findByRole('link', { name: 'Sign in with Login.gov' })).toBeVisible();
  expect(screen.queryByRole('button', cancel)).not.toBeInTheDocument();
  expect(screen.getByRole('checkbox', { name: 'Select Retirement Services Demo' })).not.toBeChecked();
  expect(calls.filter(call => call.method === 'POST' && call.url.endsWith('/requests'))).toHaveLength(1);
});

it('rebinds a restored page to the new session and its lower selection revision',async()=>{
 let sessionCount=0; const old:Schema['SelectionState']={revision:9,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:[],pending_request_services:[]};
 const fresh:Schema['SelectionState']={...old,revision:2,manual_service_ids:['health'],connected_service_ids:['health']};
 const {user,calls}=await start({statuses:[status('retirement'),status('health')],handle:c=>c.url==='/api/session'?response({authenticated:true,csrf_token:++sessionCount===1?'old-csrf':'new-csrf',expires_at:expires()}):c.url==='/api/selections'&&c.method==='GET'?response(sessionCount===1?old:fresh):undefined});
 await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'});fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
 expect(await screen.findByRole('button',{name:'Disconnect Health Coverage Demo'})).toBeVisible();expect(screen.queryByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeNull();
 await user.click(screen.getByRole('checkbox',{name:'Select Retirement Services Demo'}));await waitFor(()=>expect(calls.filter(c=>c.url==='/api/selections'&&c.method==='PUT').at(-1)?.body).toEqual(expect.objectContaining({expected_revision:2})));
});

it('keeps a same-session withdrawal masked while its delete is pending across history restoration',async()=>{
 let finish!:(value:Response)=>void;const snapshot:Schema['SelectionState']={revision:3,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_activations:[],pending_withdrawals:[],pending_request_services:[]};
 const {user}=await start({selections:snapshot,handle:c=>c.url==='/api/consents/retirement'?new Promise<Response>(resolve=>{finish=resolve}):c.url==='/api/selections'&&c.method==='GET'?response(snapshot):undefined});
 await user.click(await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'}));await waitFor(()=>expect(finish).toBeDefined());fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
 await waitFor(()=>expect(screen.getByRole('button',{name:'Retry disconnect for Retirement Services Demo'})).toBeDisabled());expect(screen.queryByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeNull();await act(async()=>finish(response(undefined,204)));
});
it('retains the same-session unknown request key across history restoration',async()=>{
 let attempts=0;const snapshot:Schema['SelectionState']={revision:7,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:[],pending_request_services:['retirement'],request_generations:{retirement:1}};
 const {user,calls}=await start({selections:snapshot,handle:c=>c.url==='/api/services/retirement/requests'?++attempts===1?response({code:'unknown'},503):response(request()):undefined});
 await user.click(await screen.findByRole('button',{name:'Retry same request for Retirement Services Demo'}));await screen.findByRole('alert');fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
 await user.click(await screen.findByRole('button',{name:'Retry same request for Retirement Services Demo'}));await screen.findByText('Request pending');const mutations=calls.filter(c=>c.url==='/api/services/retirement/requests');expect(mutations).toHaveLength(2);expect(mutations[1].headers.get('Idempotency-Key')).toBe(mutations[0].headers.get('Idempotency-Key'));expect(mutations[1].headers.get('X-CAX-Operation-Generation')).toBe(mutations[0].headers.get('X-CAX-Operation-Generation'));
});

it('drops an old withdrawal mask only after validating a replacement session and ignores its late 401',async()=>{
 let finishDelete!:(value:Response)=>void,finishSession!:(value:Response)=>void;let sessions=0;
 const snapshot:Schema['SelectionState']={revision:3,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:[],pending_request_services:[]};
 const {user}=await start({selections:snapshot,handle:c=>{
  if(c.url==='/api/session')return ++sessions===1?response({authenticated:true,csrf_token:'old',expires_at:expires()}):new Promise<Response>(resolve=>{finishSession=resolve});
  if(c.url==='/api/consents/retirement')return new Promise<Response>(resolve=>{finishDelete=resolve});
  if(c.url==='/api/selections'&&c.method==='GET')return response(sessions===1?snapshot:{...snapshot,revision:1});
 }});
 await user.click(await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'}));await waitFor(()=>expect(finishDelete).toBeDefined());fireEvent(window,new PageTransitionEvent('pagehide',{persisted:true}));fireEvent(window,new PageTransitionEvent('pageshow',{persisted:true}));
 expect(screen.queryByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeNull();await act(async()=>{finishSession(response({authenticated:true,csrf_token:'new',expires_at:expires()}))});
 expect(await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();await act(async()=>{finishDelete(response({code:'expired'},401))});expect(screen.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();expect(screen.getByRole('button',{name:'Sign out'})).toBeVisible();
});
it('offers bounded verification on assurance failure and blocks unsupported provider launch',async()=>{
 const handle='v'.repeat(43);
 const {user,calls}=await start({handle:c=>{
  if(c.url==='/api/services/retirement/requests')return response({code:'assurance_required',verification_handle:handle},403);
  if(c.url==='/api/v2/verifications/'+handle+'/begin')return response({code:'verification_unsupported'},403);
 }});
 await connect(user);await user.click(screen.getByRole('button',{name:'Request access to Retirement Services Demo'}));await user.click(screen.getByRole('button',{name:'Confirm request access'}));
 await user.click(await screen.findByRole('button',{name:'Continue verification'}));
 expect(await screen.findByText(/provider profile cannot currently meet/)).toBeVisible();
 expect(calls.filter(c=>c.url==='/api/services/retirement/requests')).toHaveLength(1);
 expect(calls.find(c=>c.url.includes('/begin'))?.headers.get('X-CSRF-Token')).toBe('csrf-private');
});
it('cancels a verification offer while preserving connected services',async()=>{
 const {user,calls}=await start({handle:c=>{
  if(c.url==='/api/services/retirement/requests')return response({code:'assurance_required',verification_handle:'v'.repeat(43)},403);
  if(c.url==='/api/v2/verifications/cancel')return response(undefined,204);
 }});
 await connect(user);await user.click(screen.getByRole('button',{name:'Request access to Retirement Services Demo'}));await user.click(screen.getByRole('button',{name:'Confirm request access'}));
 await user.click(await screen.findByRole('button',{name:'Cancel verification'}));await screen.findByText(/Verification was cancelled/);
 expect(screen.getByRole('button',{name:'Disconnect Retirement Services Demo'})).toBeVisible();expect(calls.some(c=>c.method==='DELETE')).toBe(false);
});
it('recovers an unknown return after reload before fetching private service data',async()=>{
 const selections:Schema['SelectionState']={revision:1,bundles:{},manual_service_ids:['retirement'],connected_service_ids:['retirement'],pending_withdrawals:[],pending_activations:[],pending_request_services:[]};
 const {user,calls}=await start({selections,handle:c=>{
  if(c.url==='/api/session')return response({authenticated:true,csrf_token:'csrf-private',expires_at:expires(),verification_pending:true});
  if(c.url==='/api/v2/verifications')return response({state:'recovery_required',handle:'v'.repeat(43)});
  if(c.url==='/api/v2/verifications/recover')return response({state:'reconfirm',handle:'v'.repeat(43)});
 }});
 const button=await screen.findByRole('button',{name:'Recover verification return'});
 expect(calls.some(c=>c.url==='/api/my-services')).toBe(false);expect(calls.some(c=>c.url==='/api/selections')).toBe(false);
 await user.click(button);await screen.findByText(/Review and confirm your transaction separately/);await screen.findByRole('button',{name:'Disconnect Retirement Services Demo'});
 expect(calls.some(c=>c.url.endsWith('/requests')||c.url.endsWith('/launch'))).toBe(false);
});
it('exposes verification for a status-specific assurance requirement only when negotiated',async()=>{
 const {user}=await start({statuses:[status('retirement','action_required','assurance_required',[])],handle:c=>{
  if(c.url==='/api/session')return response({authenticated:true,csrf_token:'csrf-private',expires_at:expires(),verification_available:true});
  if(c.url==='/api/v2/services/retirement/verification')return response({code:'assurance_required',verification_handle:'v'.repeat(43)},403);
 }});
 await connect(user);await user.click(screen.getByRole('button',{name:'Review verification options for Retirement Services Demo'}));expect(await screen.findByRole('button',{name:'Continue verification'})).toBeVisible();
});
it('rejects an off-origin verification destination without submitting an operation again',async()=>{
 const {user,calls}=await start({statuses:[status('retirement','active','allow',['launch'])],handle:c=>{
  if(c.url.endsWith('/launch'))return response({code:'assurance_required',verification_handle:'v'.repeat(43)},403);
  if(c.url.endsWith('/begin'))return response({url:'https://attacker.example/verification/start?handle='+'v'.repeat(43)});
 }});
 await connect(user);await user.click(screen.getByRole('button',{name:'Open Retirement Services Demo'}));await user.click(screen.getByRole('button',{name:'Confirm launch'}));await user.click(await screen.findByRole('button',{name:'Continue verification'}));
 expect(await screen.findByRole('alert')).toHaveTextContent(/could not be completed/);expect(calls.filter(c=>c.url.endsWith('/launch'))).toHaveLength(1);
});

it('labels synthetic assurance distinctly without exposing private evidence', async () => {
 const {calls}=await start({authenticated:false,services:{...catalog,authentication_provider:'synthetic'} as Schema['Catalog']});
 expect(await screen.findByRole('link',{name:'Sign in with Local stronger assurance simulation'})).toHaveAttribute('href','/auth/login');
 expect(screen.queryByText(/synthetic-validated-v1|synthetic:fixture/)).not.toBeInTheDocument();
 expect(calls.map(call=>call.url).sort()).toEqual(['/api/catalog','/api/session']);
});
