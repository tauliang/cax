import { describe, expect, it } from 'vitest';
import { describeStatus, approvedInformationURL, approvedLaunchURL, formatTime } from './display';
import type { components } from './api/generated';
type Status = components['schemas']['ServiceStatus'];
function state(value: Status['state'], effect: Status['effect'] = 'allow'): Status { return { service_id: 'retirement', state: value, effect, allowed_actions: ['launch'], reason_code: 'current', policy_version: '1', decision_ref: 'decision', checked_at: '2026-01-01T00:00:00Z', valid_until: '2099-01-01T00:00:00Z' }; }
describe('status presentation', () => {
  it.each([
    ['active', 'allow', 'ready', 'Ready to use'],
    ['pending', 'action_required', 'progress', 'In progress'],
    ['action_required', 'action_required', 'attention', 'Action required'],
    ['suspended', 'deny', 'attention', 'Suspended'],
    ['expired', 'deny', 'attention', 'Expired'],
    ['unconnected', 'action_required', 'attention', 'Not connected at agency'],
    ['unavailable', 'indeterminate', 'attention', 'Service unavailable'],
    ['active', 'assurance_required', 'attention', 'Additional verification required'],
    ['active', 'deny', 'attention', 'Access not allowed'],
    ['active', 'action_required', 'attention', 'Action required'],
    ['active', 'indeterminate', 'attention', 'Service unavailable'],
  ] as const)('maps %s/%s without inventing access', (value, effect, group, label) => {
    expect(describeStatus(state(value, effect))).toEqual({ group, label });
  });
  it('treats an expired active decision as needing a new check', () => {
    expect(describeStatus({ ...state('active'), valid_until: '2020-01-01T00:00:00Z' })).toEqual({ group: 'attention', label: 'Status needs refresh' });
    expect(describeStatus({ ...state('active'), valid_until: 'bad' }).group).toBe('attention');
  });
  it('distinguishes request denial from unavailable and assurance outcomes', () => {
    expect(describeStatus({...state('action_required','deny'),reason_code:'request_denied'}).label).toBe('Request denied');
  });
  it('accepts only same-origin launch endpoints and rejects external or injected URLs', () => {
    expect(approvedLaunchURL('/launch/retirement?intent=opaque', 'https://cax.test')).toBe('https://cax.test/launch/retirement?intent=opaque');
    expect(approvedLaunchURL('https://cax.test/launch/health', 'https://cax.test')).toBe('https://cax.test/launch/health');
    for (const value of ['https://evil.test/launch/x', '//evil.test/launch/x', 'javascript:alert(1)', '/auth/login', '/launch/../auth/login', 'http://[', 'https://user:pass@cax.test/launch/x']) expect(() => approvedLaunchURL(value, 'https://cax.test')).toThrow();
  });
  it('formats valid timestamps and clearly labels invalid timestamps', () => {
    expect(formatTime('2026-01-01T00:00:00Z')).not.toBe('Not available');
    expect(formatTime('bad')).toBe('Not available');
  });
  it('accepts only same-origin information handoffs', () => {
    expect(approvedInformationURL('/information/retirement?intent=opaque','https://cax.test')).toBe('https://cax.test/information/retirement?intent=opaque');
    for (const value of ['https://evil.test/information/x','/information/../auth/login','javascript:alert(1)','https://user:pass@cax.test/information/x']) expect(()=>approvedInformationURL(value,'https://cax.test')).toThrow();
  });
});
