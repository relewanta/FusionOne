-- Non-cycling sequence stamps cannot return to an old revision after rollback,
-- delete/recreate, or A -> B -> A. Clients never supply the database stamp.
CREATE SEQUENCE owner_revision_seq AS BIGINT NO CYCLE;
CREATE FUNCTION advance_owner_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN NEW.owner_revision := nextval('owner_revision_seq'); RETURN NEW; END $$;
DO $$ DECLARE relation TEXT; BEGIN
 FOREACH relation IN ARRAY ARRAY['tariffs','bypass_packages','automation_rules'] LOOP
  EXECUTE format('ALTER TABLE %I ADD COLUMN owner_revision BIGINT NOT NULL DEFAULT nextval(''owner_revision_seq'') CHECK(owner_revision>0)',relation);
  EXECUTE format('CREATE TRIGGER owner_revision_stamp BEFORE INSERT OR UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION advance_owner_revision()',relation);
 END LOOP;
END $$;
-- Child changes participate even when a writer edits squads directly.
CREATE FUNCTION advance_tariff_squads_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP <> 'INSERT' THEN UPDATE tariffs SET owner_revision=owner_revision WHERE id=OLD.tariff_id; END IF;
 IF TG_OP <> 'DELETE' THEN
  IF TG_OP='INSERT' OR NEW.tariff_id IS DISTINCT FROM OLD.tariff_id THEN
   UPDATE tariffs SET owner_revision=owner_revision WHERE id=NEW.tariff_id;
  END IF;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER tariff_squad_owner_revision AFTER INSERT OR UPDATE OR DELETE ON tariff_squads FOR EACH ROW EXECUTE FUNCTION advance_tariff_squads_revision();
-- Settings are an aggregate; a persistent singleton avoids MAX(row_revision)
-- going backwards when the highest-version key is deleted. Statement locking
-- happens before key row locks, including non-owner/legacy settings writers.
CREATE TABLE owner_config_revisions (
 kind TEXT PRIMARY KEY CHECK(kind='settings'),
 revision BIGINT NOT NULL DEFAULT nextval('owner_revision_seq') CHECK(revision>0)
);
INSERT INTO owner_config_revisions(kind) VALUES('settings');
CREATE FUNCTION advance_settings_owner_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE owner_config_revisions SET revision=nextval('owner_revision_seq') WHERE kind='settings';
 IF NOT FOUND THEN RAISE EXCEPTION 'settings revision unavailable'; END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER settings_owner_revision BEFORE INSERT OR UPDATE OR DELETE ON settings FOR EACH STATEMENT EXECUTE FUNCTION advance_settings_owner_revision();
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check;
ALTER TABLE owner_domain_audit ADD CHECK(resource IN ('tariff','gb_package','automation','settings'));
ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_subject_id_check;
ALTER TABLE owner_domain_audit ADD CHECK(subject_id ~ '^([0-9a-f-]{36}|[1-9][0-9]{0,18})$' OR (resource='settings' AND subject_id='singleton'));
