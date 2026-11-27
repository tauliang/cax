import type { components } from './api/generated';
type Status = components['schemas']['ServiceStatus'];
export type Group = 'ready' | 'attention' | 'progress';
export function describeStatus(status: Status): { group: Group; label: string } {
  const attention = (label: string) => ({ group: 'attention' as const, label });
  if (status.state === 'unavailable' || status.effect === 'indeterminate') return attention('Service unavailable');
  if (!(Date.parse(status.valid_until) > Date.now())) return attention('Status needs refresh');
  if (status.state === 'suspended') return attention('Suspended');
  if (status.state === 'expired') return attention('Expired');
  if (status.effect === 'assurance_required') return attention('Additional verification required');
  if (status.reason_code === 'request_denied' && status.effect === 'deny') return attention('Request denied');
  if (status.state === 'pending') return { group: 'progress', label: 'In progress' };
  if (status.state === 'unconnected') return attention('Not connected at agency');
  if (status.state === 'action_required' || status.effect === 'action_required') return attention('Action required');
  if (status.effect === 'deny') return attention('Access not allowed');
  return { group: 'ready', label: 'Ready to use' };
}
export function explainStatus(status: Status): string {
  switch (status.reason_code) {
    case 'no_grant':
    case 'request_access':
      return 'The agency has not granted access. You can request access when the agency offers that action.';
    case 'request_denied':
      return 'The agency declined your request. Contact the agency for more information.';
    case 'agency_unavailable':
      return 'The agency did not return a status. Try refreshing.';
    case 'grant_active':
      return 'At the last check, the agency reported that your access was active.';
    case 'information_required':
      return 'The agency needs more information before it can make a decision.';
    default:
      return 'Contact the agency if you need more information about this status.';
  }
}

export function approvedLaunchURL(value: string, origin: string) {
  const url = new URL(value, origin);
  if (url.origin !== origin || !url.pathname.startsWith('/launch/') || url.username || url.password) throw new Error('Unapproved launch destination');
  return url.href;
}
export function approvedInformationURL(value: string, origin: string) {
  const url = new URL(value, origin);
  if (url.origin !== origin || !url.pathname.startsWith('/information/') || url.username || url.password) throw new Error('Unapproved agency destination');
  return url.href;
}
export function formatTime(date: string) {
  return Number.isNaN(Date.parse(date)) ? 'Not available' : new Date(date).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}
