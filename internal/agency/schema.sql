-- Agency-local schema. Each database is permanently bound to one service.
CREATE TABLE IF NOT EXISTS agency_metadata (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 service_id text NOT NULL
);
CREATE TABLE IF NOT EXISTS accounts (
 id text PRIMARY KEY,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS subject_aliases (
 subject text PRIMARY KEY,
 account_id text NOT NULL REFERENCES accounts(id),
 current boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX IF NOT EXISTS one_current_subject ON subject_aliases(account_id) WHERE current;
CREATE TABLE IF NOT EXISTS grants (
 account_id text PRIMARY KEY REFERENCES accounts(id),
 state text NOT NULL CHECK (state IN ('unconnected','active','denied','suspended','revoked','expired')),
 expires_at timestamptz,
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS requests (
 id text PRIMARY KEY,
 account_id text NOT NULL REFERENCES accounts(id),
 service_id text NOT NULL,
 state text NOT NULL CHECK (state IN ('pending','approved','denied','cancelled')),
 policy_version text NOT NULL,
 decision_ref text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX IF NOT EXISTS one_pending_request ON requests(account_id,service_id) WHERE state='pending';
CREATE TABLE IF NOT EXISTS idempotency (
 account_id text NOT NULL REFERENCES accounts(id),
 service_id text NOT NULL,
 operation text NOT NULL,
 key text NOT NULL,
 fingerprint text NOT NULL,
 request_id text NOT NULL REFERENCES requests(id),
 PRIMARY KEY(account_id,service_id,operation,key)
);
CREATE TABLE IF NOT EXISTS audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id text NOT NULL REFERENCES accounts(id),
 actor text NOT NULL,
 operation text NOT NULL,
 reason text NOT NULL,
 prior_state text NOT NULL,
 next_state text NOT NULL,
 policy_version text NOT NULL,
 decision_ref text NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS decisions (
 id text PRIMARY KEY,
 subject text NOT NULL,
 action text NOT NULL,
 effect text NOT NULL,
 reason text NOT NULL,
 policy_version text NOT NULL,
 proof jsonb NOT NULL,
 checked_at timestamptz NOT NULL
);
