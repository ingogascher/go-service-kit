-- Projekt-Migration 0001, die scheitert (012 TC-029).
CREATE TABLE notiz (id bigserial PRIMARY KEY, text text NOT NULL);
SELECT 1 / 0;
