-- Bestands-Datenbank (Standard-Testdaten 012): ein Auth-Service im Stand des Template unmittelbar vor dem Umstieg
-- (nach 011) — Migrationen 0001–0003 der Vorlage und die eigene Projekt-Migration 0004 (Tabelle profile) in
-- schema_migrations, die Standard-Benutzer, annas offene Sitzung und ein ungesendetes Event.
CREATE TABLE schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());
-- Users with one predefined role each, and their sessions. Names are unique regardless of case.
CREATE TABLE IF NOT EXISTS users (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name          text NOT NULL CHECK (name <> ''),
    role          text NOT NULL CHECK (role IN ('admin', 'user', 'guest')),
    active        boolean NOT NULL DEFAULT true,
    password_hash text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS users_name_key ON users (lower(name));

CREATE TABLE IF NOT EXISTS sessions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    ended_at   timestamptz
);
CREATE INDEX IF NOT EXISTS sessions_open_by_user ON sessions (user_id) WHERE ended_at IS NULL;
-- The active admins (locked and counted on every change of a user, users.ActiveAdminsQuery) are found through this
-- partial index instead of a full scan of users.
CREATE INDEX IF NOT EXISTS users_active_admins ON users (id) WHERE role = 'admin' AND active;
-- Events that belong to a change of a user and are not yet confirmed by RabbitMQ (transactional outbox of the
-- messaging building block, messaging.OutboxTable): stored in the transaction of the change, deleted after the
-- broker's confirmation, sent in the order of position.
CREATE TABLE IF NOT EXISTS event_outbox (
    position    bigserial PRIMARY KEY,
    id          uuid NOT NULL UNIQUE,
    name        text NOT NULL,
    occurred_at timestamptz NOT NULL,
    body        jsonb NOT NULL,
    trace       jsonb NOT NULL DEFAULT '{}'
);
CREATE TABLE profile (user_id uuid, bio text NOT NULL);
INSERT INTO profile (user_id, bio) VALUES ('0b7e6c1a-4f2d-4c8e-9a51-2d6f0c3e8b11', 'erste Zeile');
INSERT INTO schema_migrations (version) VALUES (1), (2), (3), (4);

INSERT INTO users (id, name, role, active, password_hash) VALUES
    ('0b7e6c1a-4f2d-4c8e-9a51-2d6f0c3e8b11', 'admin', 'admin', true, 'kein-hash-bestand'),
    ('3f0c9a7e-1b2d-4e5f-8a9b-6c7d8e9f0a1b', 'anna', 'user', true, 'kein-hash-bestand'),
    ('7a1b2c3d-4e5f-4a6b-9c7d-8e9f0a1b2c3d', 'gast', 'guest', true, 'kein-hash-bestand'),
    ('9c8b7a6f-5e4d-4c3b-8a29-1f0e9d8c7b6a', 'bernd', 'user', false, 'kein-hash-bestand');
INSERT INTO sessions (id, user_id) VALUES ('c1d2e3f4-a5b6-4c7d-8e9f-0a1b2c3d4e5f', '3f0c9a7e-1b2d-4e5f-8a9b-6c7d8e9f0a1b');
INSERT INTO event_outbox (id, name, occurred_at, body) VALUES ('5d6e7f80-9a1b-4c2d-8e3f-405162738495',
    'auth.user_changed.v1', '2026-12-12T10:00:00Z',
    '{"user_id": "3f0c9a7e-1b2d-4e5f-8a9b-6c7d8e9f0a1b", "role": "user", "status": "active", "changed_at": "2026-12-12T10:00:00Z"}');
