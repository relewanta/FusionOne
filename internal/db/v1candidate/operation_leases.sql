-- Short-lived idempotency/concurrency leases used by canonical R1 services.
CREATE TABLE operation_leases (
 key text PRIMARY KEY,
 owner uuid NOT NULL,
 expires_at timestamptz NOT NULL
);
