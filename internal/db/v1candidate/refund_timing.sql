-- A provider may confirm a refund without giving its exact completion time.
ALTER TABLE financial_events ADD COLUMN provider_refunded_at timestamptz GENERATED ALWAYS AS (CASE WHEN kind='refund' THEN paid_at ELSE NULL END) STORED;
ALTER TABLE financial_events ADD COLUMN refund_confirmed_at timestamptz;
ALTER TABLE financial_events ADD CONSTRAINT refund_time_or_confirmation_required CHECK (kind <> 'refund' OR paid_at IS NOT NULL OR refund_confirmed_at IS NOT NULL);
