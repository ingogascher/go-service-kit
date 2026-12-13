-- Projekt-Migration 0004 aus der Zeit vor dem Umstieg (Bestands-Datenbank, 012 TC-030): läuft sie noch einmal, steht
-- die Zeile doppelt da.
CREATE TABLE IF NOT EXISTS profile (user_id uuid, bio text NOT NULL);
INSERT INTO profile (user_id, bio) VALUES ('0b7e6c1a-4f2d-4c8e-9a51-2d6f0c3e8b11', 'erste Zeile');
