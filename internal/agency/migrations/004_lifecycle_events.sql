-- All mappings remain inside the owning agency database.
CREATE TABLE subscriptions (
 handle text PRIMARY KEY CHECK(length(handle) BETWEEN 32 AND 128),
 account_id text REFERENCES accounts(id), service_id text NOT NULL,
 session_id text NOT NULL, consent_id text NOT NULL,
 generation bigint NOT NULL CHECK(generation>0), expires_at timestamptz NOT NULL,
 retired boolean NOT NULL DEFAULT false
);
CREATE INDEX subscriptions_fanout ON subscriptions(account_id, service_id, expires_at) WHERE NOT retired;
CREATE TABLE event_streams (
 account_id text NOT NULL REFERENCES accounts(id), service_id text NOT NULL,
 event_type text NOT NULL CHECK(event_type IN ('request-changed','grant-changed')),
 version bigint NOT NULL CHECK(version>0), PRIMARY KEY(account_id,service_id,event_type)
);
CREATE TABLE event_outbox (
 id text PRIMARY KEY, subscription_handle text NOT NULL REFERENCES subscriptions(handle),
 event_type text NOT NULL CHECK(event_type IN ('request-changed','grant-changed')),
 aggregate_version bigint NOT NULL CHECK(aggregate_version>0),
 payload jsonb NOT NULL CHECK(octet_length(payload::text)<=65536),
 occurred_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','dead')),
 dead_at timestamptz, retain_until timestamptz,
 CHECK(expires_at>occurred_at AND expires_at<=occurred_at+interval '5 minutes'),
 CHECK((state='pending' AND dead_at IS NULL AND retain_until IS NULL) OR
       (state='dead' AND dead_at IS NOT NULL AND retain_until IS NOT NULL AND retain_until<=dead_at+interval '24 hours')),
 UNIQUE(subscription_handle,event_type,aggregate_version)
);
CREATE INDEX event_outbox_pending ON event_outbox(expires_at) WHERE state='pending';
-- Global admission is taken FIRST by Store.transaction, before actor/key and
-- account locks. Triggers run under that same transaction; overflow aborts all.
CREATE FUNCTION enqueue_lifecycle_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 typ text; svc text; ver bigint; n bigint; pending bigint; sub record;
 stamp timestamptz; expiry timestamptz; eid text; issuer text;
BEGIN
 IF TG_OP='UPDATE' AND NEW IS NOT DISTINCT FROM OLD THEN RETURN NEW; END IF;
 IF TG_TABLE_NAME='grants' AND TG_OP='INSERT' THEN RETURN NEW; END IF;
 IF TG_TABLE_NAME='grants' THEN
 IF TG_OP='UPDATE' AND
   (NEW.state,NEW.starts_at,NEW.expires_at,NEW.review_due_at,NEW.version) IS NOT DISTINCT FROM
   (OLD.state,OLD.starts_at,OLD.expires_at,OLD.review_due_at,OLD.version) THEN RETURN NEW; END IF;
 END IF;
 typ := CASE TG_TABLE_NAME WHEN 'requests' THEN 'request-changed' ELSE 'grant-changed' END;
 SELECT service_id INTO svc FROM agency_metadata WHERE singleton;
 stamp := COALESCE(NULLIF(current_setting('cax.security_now',true),'' )::timestamptz,clock_timestamp());
 issuer := COALESCE(NULLIF(current_setting('cax.agency_id',true),''),svc);
 INSERT INTO event_streams VALUES(NEW.account_id,svc,typ,1)
 ON CONFLICT(account_id,service_id,event_type) DO UPDATE SET version=event_streams.version+1 RETURNING version INTO ver;
 SELECT count(*) INTO n FROM subscriptions WHERE account_id=NEW.account_id AND service_id=svc AND NOT retired AND expires_at>stamp;
 IF n=0 THEN RETURN NEW; END IF;
 -- A database writer outside the Store API must also serialize admission.
 PERFORM pg_advisory_xact_lock(1790634828);
 DELETE FROM event_outbox WHERE (state='pending' AND expires_at<=stamp) OR (state='dead' AND retain_until<=stamp);
 SELECT count(*) INTO pending FROM event_outbox WHERE state='pending';
 IF pending+n>10000 THEN RAISE EXCEPTION 'outbox admission unavailable' USING ERRCODE='53000'; END IF;
 FOR sub IN SELECT * FROM subscriptions WHERE account_id=NEW.account_id AND service_id=svc AND NOT retired AND expires_at>stamp ORDER BY handle LOOP
  expiry:=LEAST(stamp+interval '5 minutes',sub.expires_at);
  eid:=replace(gen_random_uuid()::text,'-','');
  INSERT INTO event_outbox(id,subscription_handle,event_type,aggregate_version,occurred_at,expires_at,payload)
  VALUES(eid,sub.handle,typ,ver,stamp,expiry,jsonb_build_object(
   'id',eid,'version','1.0.0','issuer',issuer,'audience','cax','service_id',svc,'type',typ,
   'occurred_at',to_char(stamp AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
   'expires_at',to_char(expiry AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
   'aggregate_version',ver,'subscription_handle',sub.handle,'consent_generation',sub.generation));
 END LOOP;
 RETURN NEW;
END $$;
CREATE TRIGGER request_lifecycle AFTER INSERT OR UPDATE ON requests FOR EACH ROW EXECUTE FUNCTION enqueue_lifecycle_change();
CREATE TRIGGER grant_lifecycle AFTER INSERT OR UPDATE ON grants FOR EACH ROW EXECUTE FUNCTION enqueue_lifecycle_change();
-- Statement admission precedes row locks even for SQL fixture/operator writers.
CREATE FUNCTION lifecycle_admission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN PERFORM pg_advisory_xact_lock(1790634828); RETURN NULL; END $$;
CREATE TRIGGER request_admission BEFORE INSERT OR UPDATE OR DELETE ON requests FOR EACH STATEMENT EXECUTE FUNCTION lifecycle_admission();
CREATE TRIGGER grant_admission BEFORE INSERT OR UPDATE OR DELETE ON grants FOR EACH STATEMENT EXECUTE FUNCTION lifecycle_admission();
CREATE TRIGGER account_admission BEFORE INSERT OR UPDATE OR DELETE ON accounts FOR EACH STATEMENT EXECUTE FUNCTION lifecycle_admission();
ALTER TABLE grants ADD COLUMN activation_observed boolean NOT NULL DEFAULT true;
UPDATE grants SET activation_observed=false WHERE starts_at>clock_timestamp();
CREATE FUNCTION lifecycle_schedule() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.starts_at IS DISTINCT FROM OLD.starts_at THEN
   NEW.activation_observed := NEW.starts_at IS NULL OR NEW.starts_at <= COALESCE(NULLIF(current_setting('cax.business_now',true),'')::timestamptz,clock_timestamp());
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER grant_schedule BEFORE UPDATE ON grants FOR EACH ROW EXECUTE FUNCTION lifecycle_schedule();
CREATE TRIGGER subscription_admission BEFORE INSERT OR UPDATE OR DELETE ON subscriptions FOR EACH STATEMENT EXECUTE FUNCTION lifecycle_admission();
CREATE TRIGGER outbox_admission BEFORE INSERT OR UPDATE OR DELETE ON event_outbox FOR EACH STATEMENT EXECUTE FUNCTION lifecycle_admission();
CREATE FUNCTION lifecycle_capacity_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF (SELECT count(*) FROM event_outbox WHERE state='pending')>10000 THEN
   RAISE EXCEPTION 'outbox admission unavailable' USING ERRCODE='53000';
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER outbox_capacity AFTER INSERT OR UPDATE ON event_outbox FOR EACH STATEMENT EXECUTE FUNCTION lifecycle_capacity_guard();
