-- One-time legacy cap anchored to the original update, never upgrade time.
ALTER TABLE grants ADD COLUMN starts_at timestamptz;
ALTER TABLE grants ADD COLUMN review_due_at timestamptz;
ALTER TABLE grants ADD COLUMN approval_version bigint NOT NULL DEFAULT 1 CHECK(approval_version > 0);
ALTER TABLE grants ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK(version > 0);
UPDATE grants SET expires_at=updated_at+interval '24 hours' WHERE expires_at IS NULL AND state IN ('active','suspended');
-- Preserve fixed expiry exactly, even when updated_at is later than expiry.
UPDATE grants SET starts_at=LEAST(updated_at,expires_at-interval '1 microsecond') WHERE expires_at IS NOT NULL;
ALTER TABLE grants ADD CONSTRAINT grant_interval CHECK ((starts_at IS NULL AND expires_at IS NULL) OR (starts_at IS NOT NULL AND expires_at IS NOT NULL AND starts_at < expires_at));
ALTER TABLE grants ADD CONSTRAINT finite_live_grant CHECK(state NOT IN ('active','suspended') OR expires_at IS NOT NULL);
ALTER TABLE grants ADD CONSTRAINT grant_review_interval CHECK(review_due_at IS NULL OR (review_due_at >= starts_at AND review_due_at < expires_at));
CREATE TABLE grant_reviews (
 id text PRIMARY KEY,
 account_id text NOT NULL REFERENCES accounts(id),
 approval_version bigint NOT NULL,
 due_at timestamptz NOT NULL,
 state text NOT NULL DEFAULT 'due' CHECK(state IN ('due','keep','revoke','expired')),
 decision_ref text NOT NULL DEFAULT '',
 decided_at timestamptz,
 UNIQUE(account_id,approval_version)
);
CREATE TABLE grant_idempotency (
 actor text NOT NULL,
 key text NOT NULL,
 fingerprint text NOT NULL,
 account_id text NOT NULL REFERENCES accounts(id),
 result jsonb NOT NULL,
 PRIMARY KEY(actor,key)
);
