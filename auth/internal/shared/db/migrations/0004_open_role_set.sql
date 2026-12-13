-- The role set belongs to the project (Options.Roles): the database no longer fixes the roles. The auth service checks
-- at its start that every stored role is in the set (S-024, S-027).
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
