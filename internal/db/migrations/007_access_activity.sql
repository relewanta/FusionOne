-- Local preproduction bridge until the final R1 baseline is accepted.
-- No production upgrade is claimed; only fresh test databases apply this here.
ALTER TABLE users ADD COLUMN access_state text NOT NULL DEFAULT 'enabled' CHECK(access_state IN ('enabled','disabled','banned','recovery_hold'));
ALTER TABLE users ADD COLUMN disabled_reason text;
ALTER TABLE users ADD COLUMN last_seen_at timestamptz;
ALTER TABLE users ADD COLUMN activity_expires_at timestamptz;
ALTER TABLE users ADD CONSTRAINT activity_deadline CHECK((last_seen_at IS NULL)=(activity_expires_at IS NULL) AND (activity_expires_at IS NULL OR activity_expires_at>last_seen_at));
UPDATE users SET access_state='disabled',disabled_reason='legacy_inactive_requires_review' WHERE is_active IS NOT TRUE;
ALTER TABLE users ADD CONSTRAINT access_reason_required CHECK(access_state='enabled' OR NULLIF(disabled_reason,'') IS NOT NULL);
CREATE FUNCTION guard_account_access_state() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.is_active IS DISTINCT FROM OLD.is_active AND NEW.access_state=OLD.access_state THEN RAISE EXCEPTION 'explicit_access_state_command_required'; END IF;
 -- Existing fixture inserts may declare the old inactive flag. It can only
 -- restrict access, never turn an explicit disabled/banned state back on.
 IF TG_OP='INSERT' AND NEW.is_active IS NOT TRUE AND NEW.access_state='enabled' THEN
  NEW.access_state='disabled';NEW.disabled_reason='legacy_inactive_requires_review';
 END IF;
 NEW.is_active=(NEW.access_state='enabled');RETURN NEW;
END $$;
CREATE TRIGGER canonical_account_access BEFORE INSERT OR UPDATE ON users FOR EACH ROW EXECUTE FUNCTION guard_account_access_state();
UPDATE users SET is_active=(access_state='enabled');
ALTER TABLE users ALTER COLUMN is_active SET NOT NULL;
CREATE TABLE user_delivery_state (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 channel text NOT NULL CHECK(channel IN ('telegram','email')),
 state text NOT NULL CHECK(state IN ('unknown','available','unreachable')),
 checked_at timestamptz NOT NULL DEFAULT NOW(), PRIMARY KEY(user_id,channel)
);
CREATE INDEX user_activity_retention ON users(activity_expires_at,id) WHERE activity_expires_at IS NOT NULL;
