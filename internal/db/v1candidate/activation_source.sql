-- Only the verified registration method, not referral/campaign attribution.
-- Existing accounts stay unknown; no retrospective identity inference/backfill.
ALTER TABLE users ADD COLUMN signup_source text CHECK(signup_source IN ('email_otp','telegram_assertion'));
CREATE FUNCTION immutable_signup_source() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF NEW.signup_source IS DISTINCT FROM OLD.signup_source THEN RAISE EXCEPTION 'immutable_signup_source'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER immutable_signup_source BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION immutable_signup_source();
