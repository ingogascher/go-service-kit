-- Tables of the test project (standard test data "Test-Projekt", 012): the tenant of a user (own claim tenant) and
-- the calls of its hook.
CREATE TABLE IF NOT EXISTS testprojekt_tenants (
    user_id uuid PRIMARY KEY,
    tenant  text NOT NULL
);

CREATE TABLE IF NOT EXISTS testprojekt_hook_calls (
    position bigserial PRIMARY KEY,
    user_id  uuid NOT NULL,
    kind     text NOT NULL,
    role     text NOT NULL,
    status   text NOT NULL
);
