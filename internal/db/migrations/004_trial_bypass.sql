-- Freeze the optional traffic allowance with the original trial request.
ALTER TABLE initial_benefit_pending ADD COLUMN bypass_bytes BIGINT NOT NULL DEFAULT 0 CHECK (bypass_bytes BETWEEN 0 AND 1000000000000);
CREATE TABLE trial_bypass_grants (
 user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 traffic_bytes BIGINT NOT NULL CHECK (traffic_bytes BETWEEN 1 AND 1000000000000),
 granted_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE OR REPLACE FUNCTION merge_onboarding_state(primary_id UUID, secondary_id UUID) RETURNS VOID LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO user_legal_acceptances(user_id,version,source,document_refs,accepted_at)
 SELECT primary_id,version,source,document_refs,accepted_at FROM user_legal_acceptances WHERE user_id=secondary_id
 ON CONFLICT(user_id,version) DO NOTHING;
 UPDATE trial_bypass_grants SET user_id=primary_id WHERE user_id=secondary_id;
 INSERT INTO initial_benefit_pending(user_id,days,devices,bypass_bytes)
 SELECT primary_id,days,devices,bypass_bytes FROM initial_benefit_pending WHERE user_id=secondary_id
 AND (NOT EXISTS(SELECT 1 FROM user_benefits WHERE user_id=primary_id AND benefit_type='initial_trial')
 OR (bypass_bytes>0 AND NOT EXISTS(SELECT 1 FROM trial_bypass_grants WHERE user_id=primary_id)))
 ON CONFLICT(user_id) DO NOTHING;
 DELETE FROM initial_benefit_pending WHERE user_id=primary_id AND EXISTS(SELECT 1 FROM user_benefits WHERE user_id=primary_id AND benefit_type='initial_trial')
 AND (bypass_bytes=0 OR EXISTS(SELECT 1 FROM trial_bypass_grants WHERE user_id=primary_id));
END $$;
