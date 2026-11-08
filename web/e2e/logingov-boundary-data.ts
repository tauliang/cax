import { execFile } from 'node:child_process';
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
