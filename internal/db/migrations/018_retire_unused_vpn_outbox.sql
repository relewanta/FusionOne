-- T035: the superseded outbox has no Go consumer. Legacy mode still has its
-- existing vpn_reconcile queue until explicit R1 runtime cutover. Do not apply
-- this migration to live data during development; validate only owned scratch.
-- No CASCADE: an unexpected dependency fails visibly instead of deleting it.
DROP TRIGGER IF EXISTS users_vpn_sync ON users;
DROP FUNCTION IF EXISTS queue_vpn_sync();
DROP TABLE IF EXISTS vpn_sync_outbox;
DROP SEQUENCE IF EXISTS vpn_sync_revision_seq;
