-- Resource accounting only. Daily bytes for users remain in their existing
-- FK-backed ledger, including pre-upgrade usage and account merge handling.
CREATE TABLE support_ingress_usage (
 actor_key TEXT NOT NULL,
 day DATE NOT NULL,
 staff_bytes BIGINT NOT NULL DEFAULT 0 CHECK(staff_bytes>=0),
 window_start TIMESTAMPTZ NOT NULL,
 requests INTEGER NOT NULL CHECK(requests>0 AND requests<=15),
 PRIMARY KEY(actor_key,day)
);
