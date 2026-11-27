import { execFile, spawn } from 'node:child_process';
import { join } from 'node:path';
import { promisify } from 'node:util';

const execute = promisify(execFile);
export type Agency = 'A' | 'B';

export async function readAgency<T>(agency: Agency, query: string): Promise<T> {
  try {
    const dsn = new URL(process.env['CAX_AGENCY_' + agency + '_DSN'] ?? '');
    if (dsn.hostname !== '127.0.0.1' || !dsn.port || dsn.protocol !== 'postgres:') throw new Error();
    const { stdout } = await execute('psql', ['-X', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', query], {
      env: {
        PATH: process.env.PATH, PGHOST: dsn.hostname, PGPORT: dsn.port,
        PGDATABASE: decodeURIComponent(dsn.pathname.slice(1)),
        PGUSER: decodeURIComponent(dsn.username), PGPASSWORD: decodeURIComponent(dsn.password),
        PGOPTIONS: '-c default_transaction_read_only=on',
      }, timeout: 5_000,
    });
    return JSON.parse(stdout.trim()) as T;
  } catch {
    throw new Error('The read-only query on an owned agency test database failed.');
  }
}

export type Subscription = {
  handle: string; account_id: string; session_id: string; consent_id: string; subject: string;
  generation: number; retired: boolean; expired: boolean; expires_at: string;
};

export function readSubscriptions(agency: Agency) {
  return readAgency<Subscription[]>(agency, `
    SELECT COALESCE(json_agg(row_to_json(s)), '[]'::json) FROM (
      SELECT b.handle,b.account_id,b.session_id,b.consent_id,a.subject,b.generation,b.retired,
        b.expires_at<=clock_timestamp() AS expired,b.expires_at
      FROM subscriptions b JOIN subject_aliases a USING(account_id)
    ) s`);
}

export function liveSubscriptions(rows: Subscription[]) {
  return rows.filter(row => !row.retired && !row.expired);
}

export function replayRetiredEvent(root: string, event: Record<string, unknown>) {
  return new Promise<void>((resolve, reject) => {
    const fail = () => reject(new Error('The owned CAX listener did not acknowledge the retired event.'));
    const child = spawn(join(root, 'send-lifecycle-probe'), [root], { stdio: ['pipe', 'ignore', 'ignore'], timeout: 5_000 });
    child.on('error', fail);
    child.stdin.on('error', fail);
    child.on('close', code => { if (code === 0) resolve(); else fail(); });
    child.stdin.end(JSON.stringify(event));
  });
}

export async function deliveryAcknowledgements(root: string, portal: string) {
  const host = 'agency-a.localhost';
  const port = Number(new URL(portal).port) + 1362;
  try {
    const { stdout } = await execute('curl', ['--disable', '--silent', '--show-error', '--fail', '--noproxy', '*',
      '--resolve', `${host}:${port}:127.0.0.1`, '--cacert', join(root, 'keys/public/ca.crt'),
      '--cert', join(root, 'keys/cax/tls.crt'), '--key', join(root, 'keys/cax/tls.key'),
      `https://${host}:${port}/internal/v1/delivery-metrics`], { env: { PATH: process.env.PATH }, timeout: 5_000 });
    const count = JSON.parse(stdout).delivered;
    if (!Number.isSafeInteger(count) || count < 0) throw new Error();
    return count as number;
  } catch {
    throw new Error('The owned agency acknowledgement counter could not be read.');
  }
}
