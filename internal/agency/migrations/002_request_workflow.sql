ALTER TABLE requests DROP CONSTRAINT requests_state_check;
ALTER TABLE requests ADD CONSTRAINT requests_state_check CHECK (state IN ('pending','information_required','approved','denied','cancelled'));
ALTER TABLE requests ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0);
ALTER TABLE requests ADD COLUMN prompt_version bigint NOT NULL DEFAULT 0 CHECK (prompt_version >= 0);
ALTER TABLE requests ADD COLUMN prompt text NOT NULL DEFAULT '';
ALTER TABLE requests ADD COLUMN response text NOT NULL DEFAULT '';
DROP INDEX IF EXISTS one_pending_request;
CREATE UNIQUE INDEX one_open_request ON requests(account_id,service_id) WHERE state IN ('pending','information_required');
CREATE TABLE workflow_idempotency (
 actor text NOT NULL, operation text NOT NULL, key text NOT NULL,
 fingerprint text NOT NULL, request_id text NOT NULL REFERENCES requests(id),
 result_state text NOT NULL, result_version bigint NOT NULL, result_prompt_version bigint NOT NULL,
 PRIMARY KEY(actor,operation,key)
);
CREATE TABLE information_responses (
 request_id text NOT NULL REFERENCES requests(id), prompt_version bigint NOT NULL,
 prompt text NOT NULL, response text NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(request_id,prompt_version)
);
