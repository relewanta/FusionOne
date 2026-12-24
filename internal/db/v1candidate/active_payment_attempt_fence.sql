-- A user can have only one provider invoice whose outcome still needs a
-- decision. Claim() also takes the user row lock; this index is the durable
-- backstop for every writer, including future paths that omit that lock.
CREATE UNIQUE INDEX one_active_attempt_per_user
 ON payment_attempts(user_id)
 WHERE state IN ('creating','unknown','pending');
