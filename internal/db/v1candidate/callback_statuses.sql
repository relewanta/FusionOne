-- Authenticated callbacks are observations; disputes/partial refunds require operator review.
ALTER TABLE payment_inbox DROP CONSTRAINT payment_inbox_status_check;
ALTER TABLE payment_inbox ADD CONSTRAINT payment_inbox_status_check CHECK(status IN ('PENDING','CONFIRMED','CANCELED','CHARGEBACKED','PARTIALLY_REFUNDED','DISPUTED'));
