-- Existing paid_at is the provider time; never populate it with receipt time.
ALTER TABLE financial_events ALTER COLUMN paid_at DROP NOT NULL;
ALTER TABLE financial_events ADD COLUMN provider_paid_at timestamptz GENERATED ALWAYS AS (CASE WHEN kind='paid' THEN paid_at ELSE NULL END) STORED;
-- Historical events cannot be rewritten to invent a first confirmation time.
ALTER TABLE financial_events ADD COLUMN payment_confirmed_at timestamptz;
ALTER TABLE financial_events ADD CONSTRAINT paid_time_or_confirmation_required CHECK (kind <> 'paid' OR paid_at IS NOT NULL OR payment_confirmed_at IS NOT NULL);
