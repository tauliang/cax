ALTER TABLE event_outbox ADD COLUMN attempts integer NOT NULL DEFAULT 0 CHECK(attempts>=0);
ALTER TABLE event_outbox ADD COLUMN next_attempt timestamptz NOT NULL DEFAULT COALESCE(NULLIF(current_setting('cax.security_now',true),'')::timestamptz,clock_timestamp());
ALTER TABLE event_outbox ADD COLUMN lease_token text;
ALTER TABLE event_outbox ADD COLUMN lease_until timestamptz;
ALTER TABLE event_outbox ADD CHECK ((lease_token IS NULL)=(lease_until IS NULL));
CREATE INDEX event_delivery_due ON event_outbox(next_attempt) WHERE state='pending';
-- Minimal diagnostics have no subscription/account/session/consent or payload.
CREATE TABLE event_deadletters (
 id text PRIMARY KEY, outcome text NOT NULL CHECK(outcome IN ('expired','legacy')),
 attempts integer NOT NULL, dead_at timestamptz NOT NULL, retain_until timestamptz NOT NULL,
 CHECK(retain_until<=dead_at+interval '24 hours')
);
INSERT INTO event_deadletters SELECT id,'legacy',0,dead_at,retain_until FROM event_outbox WHERE state='dead';
DELETE FROM event_outbox WHERE state='dead';
CREATE FUNCTION expire_lifecycle_events(stamp timestamptz) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(1790634828);
 DELETE FROM event_deadletters WHERE retain_until<=stamp;
 WITH expired AS (DELETE FROM event_outbox WHERE state='pending' AND expires_at<=stamp RETURNING id,attempts,expires_at)
 INSERT INTO event_deadletters SELECT id,'expired',attempts,expires_at,expires_at+interval '24 hours' FROM expired WHERE expires_at+interval '24 hours'>stamp ON CONFLICT DO NOTHING;
 -- Retention is also count bounded. Oldest diagnostics may be dropped early.
 DELETE FROM event_deadletters WHERE id IN (SELECT id FROM event_deadletters ORDER BY dead_at DESC,id OFFSET 10000);
 DELETE FROM event_outbox WHERE state='dead' AND retain_until<=stamp;
 DELETE FROM subscriptions WHERE expires_at<=stamp AND NOT EXISTS(SELECT 1 FROM event_outbox WHERE subscription_handle=handle);
END $$;
CREATE FUNCTION wake_lifecycle_delivery() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN PERFORM pg_notify('cax_lifecycle_delivery',''); RETURN NULL; END $$;
-- PostgreSQL publishes only after COMMIT; rollback is silent. No identifiers.
CREATE TRIGGER event_delivery_wake AFTER INSERT ON event_outbox FOR EACH ROW EXECUTE FUNCTION wake_lifecycle_delivery();
CREATE TRIGGER subscription_delivery_wake AFTER INSERT ON subscriptions FOR EACH ROW EXECUTE FUNCTION wake_lifecycle_delivery();
CREATE OR REPLACE FUNCTION enqueue_lifecycle_change() RETURNS trigger LANGUAGE plpgsql AS $$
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
 SELECT service_id,agency_id INTO svc,issuer FROM agency_metadata WHERE singleton;
 stamp := COALESCE(NULLIF(current_setting('cax.security_now',true),'' )::timestamptz,clock_timestamp());
 INSERT INTO event_streams VALUES(NEW.account_id,svc,typ,1)
 ON CONFLICT(account_id,service_id,event_type) DO UPDATE SET version=event_streams.version+1 RETURNING version INTO ver;
 SELECT count(*) INTO n FROM subscriptions WHERE account_id=NEW.account_id AND service_id=svc AND NOT retired AND expires_at>stamp;
 IF n=0 THEN RETURN NEW; END IF;
 IF issuer IS NULL THEN RAISE EXCEPTION 'agency event issuer not configured' USING ERRCODE='55000'; END IF;
 -- A database writer outside the Store API must also serialize admission.
 PERFORM pg_advisory_xact_lock(1790634828);
 PERFORM expire_lifecycle_events(stamp);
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
