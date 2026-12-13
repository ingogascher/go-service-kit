# Changelog

Je Version: geänderte Migrationen, Wege und Events — oder dass sich nichts davon ändert.

## v0.1.0

Erste Version: Gateway, Auth-Service und Go-Bausteine aus `my-claude-template` (Stand 0.8.0) mit den
Erweiterungspunkten Rollen-Set, Routentabelle, Passwortregel, Laufzeiten, eigene Claims, Hook und Migrationen des
Projekts.

- **Migrationen:** `0001`–`0003` wie im Template; neu `0004` (`users.role` ohne feste Rollen-Liste). Eigene Buchhaltung
  `go_service_kit_migrations`; eine Datenbank von vor dem Modul wird beim ersten `migrate` übernommen.
- **Wege:** unverändert gegenüber dem Auth-Service des Template.
- **Events:** `auth.user_changed.v1` — `role` ist eine Zeichenkette (Rollenname) statt eines der drei Rollen; alte
  Events bleiben gültig.
