CREATE TABLE reviewer_identities (
 id text PRIMARY KEY, password_hash text NOT NULL, roles text[] NOT NULL,
 applicant_account_id text REFERENCES accounts(id), seeded_local boolean NOT NULL DEFAULT false
);
CREATE TABLE reviewer_security_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 principal text NOT NULL, operation text NOT NULL, outcome text NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
