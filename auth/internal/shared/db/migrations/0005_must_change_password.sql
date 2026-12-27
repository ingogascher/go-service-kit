-- Whether the user has a start password (first admin, created or reset by an admin) and has to change it before anything
-- else. Users from before keep their password.
ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password boolean NOT NULL DEFAULT false;
