-- Pin only an explicitly configured agency identity. Legacy databases may remain
-- unbound until trusted startup configuration supplies AgencyID; no service-ID
-- placeholder is persisted. Existing outbox payloads remain immutable.
ALTER TABLE agency_metadata ADD COLUMN agency_id text CHECK(length(agency_id) BETWEEN 1 AND 64);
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
