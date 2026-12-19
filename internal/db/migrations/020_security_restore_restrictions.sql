-- Append-only local projection of independently verified external restrictive
-- intents. Not a replacement for off-node inventory or owner authentication.
CREATE TABLE security_restrictions (
 operation_id uuid PRIMARY KEY,
 subject_kind text NOT NULL CHECK(subject_kind IN ('admin','user','remote_identity')),
 subject_id text NOT NULL CHECK(length(subject_id) BETWEEN 1 AND 256),
 revision bigint NOT NULL CHECK(revision>0),
 kind text NOT NULL CHECK(kind IN ('logout','revoke_all','role_remove','role_downgrade','ban','auth_revision','password_change','vpn_retire')),
 payload_hash text NOT NULL CHECK(payload_hash ~ '^[a-f0-9]{64}$'),
 restore_epoch uuid NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX security_restriction_subject ON security_restrictions(subject_kind,subject_id,kind);
