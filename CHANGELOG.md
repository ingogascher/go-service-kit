# Changelog

Je Version: geänderte Migrationen, Wege und Events — oder dass sich nichts davon ändert.

## v0.2.1

Die CI behält das Token des Laufs nicht im Checkout (Vorhaben 014).

- **Migrationen:** keine.
- **Wege:** keine Änderung.
- **Events:** keine Änderung.
- **CI:** der Checkout setzt `persist-credentials: false` — das Token des Laufs steht nach dem Checkout nicht mehr in
  `.git/config`, kein späterer Schritt kann damit ins Repo schreiben.

## v0.2.0

Die Komponenten halten sich genauer an ihre Verträge (Vorhaben 015).

- **Migrationen:** keine.
- **Wege:**
  - Auth-Service: ein Inhalt mit einem Feld, das der Vertrag des Wegs nicht nennt (Login, eigenes Passwort ändern,
    Benutzer anlegen, Rolle ändern, Passwort zurücksetzen; auch ein Feldname in anderer Groß- und Kleinschreibung),
    antwortet 400 `{"error": "invalid_request"}` — vor Benutzer, Rolle, Passwort und Login-Bremse, nach Token und
    Rolle des Aufrufers; nichts ändert sich, ein Login zählt nicht als Fehlversuch. Bisher wurde das Feld übergangen
    (beim eigenen Passwort auch eine mitgeschickte Benutzer-ID).
  - Auth-Service: jede Antwort 429 der Login-Bremse (Login, eigenes Passwort ändern) trägt `Retry-After` mit den
    Sekunden bis zur Freigabe (aufgerundet, mindestens 1).
  - Auth-Service: Rolle ändern auf dieselbe Rolle, Deaktivieren eines Deaktivierten und Reaktivieren eines Aktiven
    antworten 200 wie bisher, rufen aber den Hook nicht auf und schreiben keine Logzeile zu Anmeldung und Verwaltung;
    der letzte aktive Admin, der `admin` bleibt, bekommt 200.
  - Gateway: jede Antwort trägt `X-Content-Type-Options: nosniff` und `Referrer-Policy: no-referrer` (der Wert des
    Gateways ersetzt einen des Service); `Cache-Control: no-store` auf jeder eigenen Antwort des Gateways und auf jeder
    Antwort eines Service ohne eigenen `Cache-Control` — ein Service mit eigenem, nicht leerem Wert behält ihn.
  - Router des Moduls (`jsonhttp.NewServeMux`; Gateway, Auth-Service, jeder Service): ein unnormalisierter Pfad
    (`//`, `.`, `..`, auch prozent-kodiert, oder die Wurzel eines Teilbaums ohne Schrägstrich) antwortet 404
    `{"error": "not_found"}` statt 307 mit HTML. `jsonhttp.NewServeMux` liefert dafür `*jsonhttp.ServeMux` (bettet
    `*http.ServeMux` ein); `tokencheck.Register` nimmt diesen Router (`*jsonhttp.ServeMux` statt `*http.ServeMux`), damit
    jeder Service seine Wege am Router des Moduls registriert.
- **Events:** kein `auth.user_changed.v1` mehr bei einem Aufruf ohne Änderung; das Schema bleibt.

## v0.1.0

Erste Version: Gateway, Auth-Service und Go-Bausteine aus `my-claude-template` (Stand 0.8.0) mit den
Erweiterungspunkten Rollen-Set, Routentabelle, Passwortregel, Laufzeiten, eigene Claims, Hook und Migrationen des
Projekts.

- **Migrationen:** `0001`–`0003` wie im Template; neu `0004` (`users.role` ohne feste Rollen-Liste). Eigene Buchhaltung
  `go_service_kit_migrations`; eine Datenbank von vor dem Modul wird beim ersten `migrate` übernommen.
- **Wege:** unverändert gegenüber dem Auth-Service des Template.
- **Events:** `auth.user_changed.v1` — `role` ist eine Zeichenkette (Rollenname) statt eines der drei Rollen; alte
  Events bleiben gültig.
