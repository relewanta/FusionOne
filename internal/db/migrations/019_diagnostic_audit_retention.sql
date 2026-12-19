-- LOG-01: diagnostic administrative audit expires after180days. This does NOT
-- touch payments, user_logs of unknown classification, financial documents,
-- candidate admin_audit resolution/source journals, restore/VPN attempt history.
-- No live database is changed by development; migration tested on scratch.
CREATE OR REPLACE FUNCTION owner_audit_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' AND OLD.resource<>'user_access' AND OLD.created_at<=clock_timestamp()-interval '180 days' THEN RETURN OLD; END IF;
 RAISE EXCEPTION 'domain audit is append only until retention expires';
END $$;

CREATE FUNCTION expire_diagnostic_audit() RETURNS void LANGUAGE plpgsql AS $$
DECLARE cutoff timestamptz := clock_timestamp()-interval '180 days';
BEGIN
 -- One bounded maintenance transaction; never an HTTP caller-provided cutoff.
 PERFORM pg_advisory_xact_lock(hashtextextended('fusion:diagnostic-audit-expiry',0));
 DELETE FROM admin_audit_events WHERE id IN (SELECT id FROM admin_audit_events WHERE created_at<=cutoff ORDER BY id LIMIT 5000);
 -- Access mutation provenance is deliberately kept until its independent
 -- financial/access-source retention classification is accepted.
 DELETE FROM owner_domain_audit WHERE resource<>'user_access' AND id IN (SELECT id FROM owner_domain_audit WHERE resource<>'user_access' AND created_at<=cutoff ORDER BY id LIMIT 5000);
END $$;
