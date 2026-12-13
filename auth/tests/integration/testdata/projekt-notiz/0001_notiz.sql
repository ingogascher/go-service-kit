-- Projekt-Migration 0001 (012 TC-029, TC-030): eine eigene Tabelle des Projekts.
CREATE TABLE notiz (id bigserial PRIMARY KEY, text text NOT NULL);
