-- The active admins (locked and counted on every change of a user, users.ActiveAdminsQuery) are found through this
-- partial index instead of a full scan of users.
CREATE INDEX IF NOT EXISTS users_active_admins ON users (id) WHERE role = 'admin' AND active;
