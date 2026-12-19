-- Journal object intent before storage I/O; no object is created without a row.
ALTER TABLE files ADD COLUMN support_state TEXT NOT NULL DEFAULT 'ready'
 CHECK(support_state IN ('staged','ready','attached'));
ALTER TABLE files ADD COLUMN staged_until TIMESTAMPTZ NOT NULL DEFAULT NOW()+INTERVAL '15 minutes';
UPDATE files SET staged_until=created_at+INTERVAL '15 minutes';
UPDATE files SET support_state='attached' WHERE EXISTS(SELECT 1 FROM ticket_messages m WHERE m.media_file_id=files.id);
CREATE INDEX files_orphan_scan ON files(staged_until,id) WHERE support_state IN ('staged','ready');
-- Holds deliberately have no silent timeout: failed backup cannot expose its
-- objects to GC. Only the owning offline operation explicitly releases them.
CREATE TABLE support_file_backup_holds (
 backup_id UUID NOT NULL,
 file_id TEXT NOT NULL REFERENCES files(id) ON DELETE RESTRICT,
 PRIMARY KEY(backup_id,file_id)
);
CREATE INDEX support_file_backup_holds_file ON support_file_backup_holds(file_id);

-- Counter lives on the locked object row: a SELECT snapshot of the holds table
-- alone could miss a pin committed while GC was acquiring that row lock.
ALTER TABLE files ADD COLUMN backup_hold_count INTEGER NOT NULL DEFAULT 0 CHECK(backup_hold_count>=0);
CREATE FUNCTION guard_support_attachment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF COALESCE(NEW.media_file_id,'')<>'' THEN
  UPDATE files SET support_state='attached' WHERE id=NEW.media_file_id AND support_state IN ('ready','attached');
  IF NOT FOUND THEN RAISE EXCEPTION 'attachment unavailable'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER ticket_attachment_guard AFTER INSERT OR UPDATE OF media_file_id ON ticket_messages FOR EACH ROW EXECUTE FUNCTION guard_support_attachment();

CREATE FUNCTION count_support_backup_hold() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' THEN
  UPDATE files SET backup_hold_count=backup_hold_count+1 WHERE id=NEW.file_id;
  RETURN NEW;
 ELSE
  UPDATE files SET backup_hold_count=backup_hold_count-1 WHERE id=OLD.file_id;
  RETURN OLD;
 END IF;
END $$;
CREATE TRIGGER support_backup_hold_insert AFTER INSERT ON support_file_backup_holds FOR EACH ROW EXECUTE FUNCTION count_support_backup_hold();
CREATE TRIGGER support_backup_hold_delete AFTER DELETE ON support_file_backup_holds FOR EACH ROW EXECUTE FUNCTION count_support_backup_hold();
