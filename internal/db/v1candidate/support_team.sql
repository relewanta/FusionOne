-- Assignment is workflow metadata, never an authorization grant.
ALTER TABLE support_tickets ADD COLUMN assigned_admin_id integer REFERENCES admin_users(id) ON DELETE SET NULL;
