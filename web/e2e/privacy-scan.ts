/** Read failures are reported without leaking response bodies or errors. */
export async function collectResponseBody(read: () => Promise<string>, bodies: string[]): Promise<boolean> {
  try {
    bodies.push(await read());
    return true;
  } catch {
    return false;
  }
}

/** Return marker names so a failed assertion never prints protected values. */
export function findCanaryNames(surfaces: readonly string[], markers: Readonly<Record<string, string>>): string[] {
  return Object.keys(markers).filter(name => markers[name] && surfaces.some(surface => surface.includes(markers[name])));
}

/** Classify only fixed route shapes, never retain path identifiers or queries. */
export function privacyRoute(raw: string): 'launch' | 'consent' | 'logout' | 'session' | 'other' {
  const path = new URL(raw).pathname;
  if (/^\/api\/services\/[^/]+\/launch$/.test(path)) return 'launch';
  if (path === '/api/consents') return 'consent';
  if (path === '/api/logout') return 'logout';
  if (path === '/api/session') return 'session';
  return 'other';
}

export function summarizeBodyCoverage(reads: Array<{ok:boolean;status:number;method:string;route:string}>) {
  const unreadableByType: Record<string, number> = {};
  for (const read of reads) {
    if (!read.ok) {
      const key = `${read.method} ${read.status} ${read.route}`;
      unreadableByType[key] = (unreadableByType[key] ?? 0) + 1;
    }
  }
  const unreadable = reads.filter(read => !read.ok).length;
  return { attempted: reads.length, readable: reads.length - unreadable, unreadable, complete: unreadable === 0, unreadable_by_type: unreadableByType };
}

/** Forward the actual response once, retaining its bytes before navigation. */
export async function forwardLaunchResponse(route: import('@playwright/test').Route, bodies: string[]): Promise<void> {
  const response = await route.fetch({maxRedirects: 0, maxRetries: 0});
  const body = await response.body();
  bodies.push(body.toString('utf8'));
  await route.fulfill({response, body});
}
