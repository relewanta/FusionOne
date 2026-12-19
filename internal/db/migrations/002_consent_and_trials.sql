CREATE TABLE user_legal_acceptances (
 id BIGSERIAL PRIMARY KEY,
 user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 version TEXT NOT NULL,
 source TEXT NOT NULL CHECK (source IN ('web','miniapp','bot')),
 document_refs JSONB NOT NULL,
 accepted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(user_id,version)
);
ALTER TABLE initial_benefit_pending ADD COLUMN devices INTEGER NOT NULL DEFAULT 3 CHECK(devices BETWEEN 1 AND 20);
ALTER TABLE initial_benefit_pending ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE initial_benefit_pending ADD COLUMN last_error TEXT NOT NULL DEFAULT '';
ALTER TABLE initial_benefit_pending ADD COLUMN last_attempt_at TIMESTAMPTZ;
CREATE OR REPLACE FUNCTION merge_onboarding_state(primary_id UUID, secondary_id UUID) RETURNS VOID LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO user_legal_acceptances(user_id,version,source,document_refs,accepted_at)
 SELECT primary_id,version,source,document_refs,accepted_at FROM user_legal_acceptances WHERE user_id=secondary_id
 ON CONFLICT(user_id,version) DO NOTHING;
 INSERT INTO initial_benefit_pending(user_id,days,devices)
 SELECT primary_id,days,devices FROM initial_benefit_pending WHERE user_id=secondary_id
 AND NOT EXISTS(SELECT 1 FROM user_benefits WHERE user_id=primary_id AND benefit_type='initial_trial')
 ON CONFLICT(user_id) DO NOTHING;
 DELETE FROM initial_benefit_pending WHERE user_id=primary_id AND EXISTS(SELECT 1 FROM user_benefits WHERE user_id=primary_id AND benefit_type='initial_trial');
END $$;
