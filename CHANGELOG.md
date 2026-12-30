# Changelog

Je Version: geänderte Migrationen, Wege und Events — oder dass sich nichts davon ändert.

## v0.19.0

`static-app` kann dem Browser erlauben, Ton und Video auch von genannten Hosts zu laden: `STATIC_APP_MEDIA_HOSTS=video.example.org`. Ohne die Einstellung bleibt der
Sicherheitskopf, wie er war. Ein Eintrag, der kein einfacher Hostname ist, verhindert den Start.

- **Migrationen:** keine Änderung.
- **Wege:** keine Änderung.
- **Events:** keine Änderung.

## v0.18.0

Eine Datenbankabfrage bricht nach 3 Sekunden ab, auch wenn sie auf eine Sperre wartet, ebenso der Aufbau einer Verbindung. Der Wert ist fest. Der Auth-Service
antwortet dann wie bisher bei jedem Fehler der Datenbank mit 503, bei einem Fehler im Hook des Projekts mit 500. SQLite hat keine Grenze.

Umstieg:

1. Eigene Abfragen, die länger dauern, aufteilen.
2. Eigene Tabellen mit Fremdschlüssel auf `users` brauchen darauf einen Index: Das Löschen eines Kontos räumt sie in derselben Abfrage mit auf.
3. Nur mit PgBouncer davor: `statement_timeout` dort unter `ignore_startup_parameters` eintragen, sonst lehnt er die Verbindung ab. Die Grenze gilt dann nicht.

- **Migrationen:** keine Änderung; für ihre Abfragen gilt die Grenze nicht.
- **Wege:** keine Änderung.
- **Events:** keine Änderung.

## v0.17.0

Ein Admin kann ein Konto endgültig löschen. „Wer bin ich“ (`/auth/me`) prüft jetzt in der Datenbank, ob die Anmeldung noch gilt.

Umstieg:

1. **Gateway des Projekts:** `DELETE /auth/users/{id}` in die Routentabelle eintragen, sonst ist der Weg dort 404.
2. **Registry:** im Vertrags-Repo `go run github.com/ingogascher/go-service-kit/cmd/contracts@v0.17.0 sync <registry>` ausführen; das trägt `auth.user_deleted.v1` ein, vorhandene
   Empfänger bleiben. Danach die Rechte in RabbitMQ neu aufbauen (`rabbitmq-setup`), sonst darf der Auth-Service das Event nicht senden.
3. **Vertrag:** den neuen Weg und 503 bei `/auth/me` aufnehmen. Ein Frontend behandelt 503 dort als „nicht feststellbar“, nicht als abgemeldet.
4. **Empfänger:** Services mit Daten zu einer Person löschen sie bei `auth.user_deleted.v1`. Legen sie aus `auth.user_changed.v1` Daten an,
   merken sie sich die gelöschten IDs, denn eine wiederholte Änderung kann später ankommen. `auth.user_changed.v1` ohne Benutzer nicht ablehnen.
5. **Eigene Tabellen in der Auth-Datenbank:** Fremdschlüssel auf `users` brauchen `ON DELETE CASCADE`, sonst scheitert das Löschen. Der Hook
   `auth.Options.OnUserChange` wird beim Löschen nicht aufgerufen.

- **Migrationen:** keine Änderung.
- **Wege:** neu `DELETE /auth/users/{id}` (nur Admin): 204, sonst 401, 403, 404, 409 `last_admin` oder 503. `GET /auth/me` antwortet mit 401, sobald das Konto gelöscht oder gesperrt,
  das Passwort zurückgesetzt oder die Sitzung beendet ist, und mit 503 ohne Datenbank. Name, Rolle und
  `must_change_password` in der Antwort stammen weiter aus dem Token, bis es erneuert ist.
- **Events:** neu `auth.user_deleted.v1` (`user_id`, `occurred_at`). Noch nicht gesendete `auth.user_changed.v1` über die gelöschte Person entfallen.
- **Outbox:** neu `messaging.Outbox.Forget` nimmt eine gelöschte Person aus den wartenden Events.
- **Datenbank:** `ByValues` des Basistyps der Repositories ist ohne Feldwerte ein Fehler; bisher fragte es ohne Bedingung ab.

## v0.16.1

Die Übersicht nennt beim Ändern des eigenen Passworts nicht mehr fälschlich das Event `auth.user_changed.v1`; gesendet wurde es dort nie.
Migrationen, Wege und Events: keine Änderung, nach dem Update genügt `make docs`.

## v0.16.0

Auth-Service und Events greifen nur noch über das ORM GORM auf die Datenbank zu, ohne SQL als Text. Schnelle Tests laufen auf SQLite, ohne
Datenbank-Container.

**Bruch** für jedes Projekt mit eigenen Erweiterungen des Auth-Service oder eigener Datenbank. Umstieg:

1. **Erst auf v0.15.1**, dort einmal starten: Nur eine Datenbank auf dem Stand von v0.14.0 bis v0.15.1 wird übernommen. Vor dem Update ein Backup machen.
2. **Hook** (`auth.Options.OnUserChange`) und **Angaben im Token** (`auth.Options.Claims`): `auth.DB` ist jetzt `*gorm.DB` statt einer
   Schnittstelle mit SQL. Die Abfragen ziehen in ein Repository (`*_repository.go`).
3. **Eigene Migrationen** (`auth.Options.Migrations`): `[]database.Migration` in Go statt SQL-Dateien, mit neuer Buchhaltung `project_migrations`. Sie laufen auf
   einer vorhandenen Datenbank einmal von vorn: Die erste prüft darum mit `tx.Migrator().HasTable(…)`, ob die Tabelle schon da ist.
4. **Datenbank öffnen:** `database.Open(ctx, url)` statt `postgres.Open`, es liefert `*gorm.DB`; schließen mit `database.Close(db)`.
   Angaben wie `pool_max_conns` und andere mit `pool_` in `DATABASE_URL` gehen nicht mehr, der Start scheitert daran; die Obergrenze setzt das Kit (10 Verbindungen).
5. **Wartende Events:** `messaging.NewOutbox(db, …)` und `outbox.Add(ctx, tx, event)` nehmen `*gorm.DB`. Die Tabelle legt `messaging.CreateOutboxTable(tx)` an;
   eine vorhandene bleibt, wie sie ist.
6. **Testhilfe** (`auth/tests/support`): `App.DB` statt `App.Pool`; `ResetDatabase`, `Prepare`, `OnDatabase`, `SeedUsers` und `OpenSession` arbeiten mit
   `*support.Database`. Ohne `TEST_DATABASE_URL` laufen die Tests auf SQLite.
7. **Gate:** `go get -tool github.com/ingogascher/go-service-kit/cmd/policy@v0.16.0`, dann `go run github.com/ingogascher/go-service-kit/cmd/policy`. Es lehnt SQL als Text
   und Abfragen außerhalb von Repositories ab.
8. **Übersicht:** Das Datenmodell kommt aus `go run ./cmd/auth-service schema`; Datenbank und `tbls` braucht `make docs` dafür nicht mehr.

- **Migrationen:** `0001_users_sessions_outbox` legt die Tabellen an oder ergänzt in vorhandenen die Spalte `users.name_key` (Name in Kleinbuchstaben, eindeutig). Neue
  Buchhaltung `kit_migrations`; die alten Tabellen dafür bleiben ungenutzt.
- **Entfallen:** die Übernahme von Datenbanken von vor v0.14.0 und die Paketfunktion `postgres.Open`.
- **Wege und Events:** keine Änderung.

## v0.15.1

Die Übersicht des Haupt-Repos (`overview … umbrella`) bricht nicht mehr ab, wenn die Labels eines Dienstes aus mehreren Compose-Dateien
zusammenkommen; Compose gibt sie dann als Liste aus.

- **Migrationen, Wege und Events:** keine Änderung.

## v0.15.0

Das Gateway nimmt zustandsändernde Anfragen, die Anmeldung und WebSocket-Verbindungen auch von weiteren Adressen an, etwa von der alten, solange ein
Projekt umzieht: `GATEWAY_ADDITIONAL_ORIGINS=https://alt.example,https://192.0.2.10:8443`. Ohne Eintrag gilt wie bisher nur `PROJECT_URL`.

- Es zählt der genaue Wert aus Schema, Host und Port. Ein Eintrag mit Pfad (auch nur `/` am Ende), Platzhalter, Umlaut (statt `xn--…`) oder ausgeschriebenem Standard-Port
  verhindert den Start, die Meldung nennt ihn.
- Das Compose des Gateways muss die Variable durchreichen: `GATEWAY_ADDITIONAL_ORIGINS: ${GATEWAY_ADDITIONAL_ORIGINS:-}`.
- Ob das Token-Cookie Secure trägt, folgt weiter allein `PROJECT_URL`. Ist sie `https`, geht die Anmeldung unter einer weiteren `http`-Adresse nicht: Der
  Browser speichert das Cookie dort nicht.
- **Migrationen, Wege und Events:** keine Änderung.

## v0.14.3

**Datenschutz:** Traces verlassen einen Service ohne Adresse und Browserkennung des Aufrufers und ohne die Parameter einer Anfrage, auch beim
Aufruf eines anderen Service. Bisher standen sie an jedem Schritt.

- **Migrationen, Wege und Events:** keine Änderung.

## v0.14.2

`static-app`: Auch Teile einer App, die erst später geladen werden und deren Name einen Hash in Groß- und Kleinbuchstaben trägt
(`chunk-7x2LAd_t.js`), behält der Browser jetzt dauerhaft. Bisher fragte er sie bei jedem Laden neu an.

- **Migrationen, Wege und Events:** keine Änderung.

## v0.14.1

**Sicherheit:** Ein gesperrter, herabgestufter oder zurückgesetzter Admin konnte das mit seinem noch gültigen Token selbst rückgängig
machen. Die Benutzerverwaltung und `POST /auth/password` prüfen jetzt in der Datenbank, ob die Sitzung offen, das Konto aktiv und die Rolle noch
erlaubt ist: sonst 401 `unauthorized` bzw. 403 `forbidden`. An anderen Services gilt ein ausgestelltes Token weiter bis zu seinem Ablauf.

Setzt ein Admin ein Passwort genau während einer Anmeldung zurück oder sperrt er das Konto, wird die Anmeldung abgelehnt; bisher blieb
diese eine Sitzung offen.

- **Migrationen, Wege und Events:** keine Änderung.

## v0.14.0

Ein Startpasswort muss geändert werden, dazu Testpersonen für die Entwicklung.

**Bruch:** Der Zwang gilt immer, eine Einstellung zum Abschalten gibt es nicht. Jedes Frontend braucht eine Seite „Neues Passwort“,
sonst kommt eine Person mit Startpasswort nicht weiter. Jeder Vertrag mit den Antworten zur angemeldeten Person braucht das Feld
`must_change_password`.

- **Startpasswort** hat, wer sein Passwort nicht selbst gewählt hat: der erste Admin, ein von einem Admin angelegtes Konto und ein
  Konto, dessen Passwort ein Admin zurückgesetzt hat. Vorhandene Konten und Testpersonen sind nicht betroffen.
- Bis zum Ändern antwortet das Gateway auf jedem Weg mit Anmeldung mit 403 `password_change_required`, das Ziel erreicht die Anfrage
  nicht. Frei sind `/auth/me`, `/auth/password`, `/auth/refresh` und `/auth/logout`. Services prüfen es nicht selbst.
- Das Kennzeichen steht als Claim `must_change_password` im Token, solange der Zwang gilt; ein Token ohne ihn, auch jedes vor dem
  Update ausgestellte, gilt als „muss nicht ändern“. Jedes Erneuern liest es neu aus der Datenbank.
- Setzt ein Admin ein Passwort zurück, während die Person es gerade ändert, gilt das des Admins; das Ändern antwortet 401.
- **Testpersonen:** `auth.Options.TestUsers` und die Befehle `seed` und `seed-large` des Auth-Service, nur in den Umgebungen `dev`
  und `test` (README, *Testpersonen*). Im Code: `auth.SeedTestUsers`, `auth.SeedLargeTestSet`.
- Code: `tokencheck.Identity` und `tokencheck.IdentityBody` tragen `MustChangePassword`. Ein eigener Claim darf nicht mehr
  `must_change_password` heißen, sonst startet der Auth-Service nicht.
- **Migrationen:** `0005_must_change_password.sql`, je Konto das Kennzeichen, vorhandene Konten ohne Zwang.
- **Wege:** `POST /auth/login`, `POST /auth/refresh`, `GET /auth/me` und `POST /auth/password` antworten zusätzlich mit
  `must_change_password`, am Gateway ebenso. `POST /auth/password` lehnt ein neues Passwort, das dem bisherigen gleicht, mit
  `equals_current` ab; verletzt das neue Passwort eine Regel, heißt der Fehler dort jetzt `invalid_user` wie im Vertrag (bisher
  `invalid_password`), Status 422 und Grund bleiben.
- **Events:** keine Änderung am Schema. Eine Testperson, die angelegt oder in Rolle oder Sperre geändert wird, löst
  `auth.user_changed.v1` aus, wie eine Änderung durch einen Admin.

### Umstieg
1. Im Vertrag `must_change_password` (boolean, immer vorhanden) in die Antworten von Login, Erneuern, `/auth/me` und `/auth/password`
   aufnehmen.
2. Im Frontend die Seite „Neues Passwort“ ergänzen: zeigen, solange `must_change_password` wahr ist. Bei 403
   `password_change_required` zuerst `POST /auth/refresh` aufrufen und das Kennzeichen der Antwort nehmen; nach dem Ändern `POST /auth/refresh` aufrufen, erst das neue Token hebt die Sperre auf.
3. Auth-Service und Gateway zusammen ausliefern, der Befehl `migrate` läuft vorher.

## v0.13.1

- `server`: Anfragezeile und Header einer Anfrage sind zusammen auf 16 KB begrenzt, darüber antwortet der Server mit 431. Bisher galt
  die Vorgabe von Go (1 MB); wenige Dutzend sehr lange Adressen konnten so den Speicher eines kleinen Service füllen.
- **Migrationen, Wege, Events:** keine Änderung. **Umstieg:** nichts zu tun.

## v0.13.0

Eine gebaute Single-Page-App ausliefern, ohne eigenen Webserver.

- Neu: Paket `staticapp` und Befehl `cmd/static-app`. Er liefert die Dateien einer gebauten App aus und für jeden Weg, der eine
  Seite ist, ihre `index.html`. Logs nach dem Log-Vertrag, Traces, `GET /healthz`, Komprimierung, Zwischenspeicherung und eine
  strenge `Content-Security-Policy` sind dabei (README, *Eine gebaute App ausliefern*).
- **Migrationen, Wege, Events:** keine Änderung. **Umstieg:** nichts zu tun.

## v0.12.0

Events nennen, wer sie ausgelöst hat (Vorhaben 059 der Workbench).

- `messaging`: Ein Event aus der Anfrage eines angemeldeten Benutzers trägt dessen Benutzer-ID und Rolle in den Headern `x-user-id`
  und `x-user-role`, nie das Token oder den Namen. `messaging.NewEvent` setzt sie aus dem Kontext, `messaging.UserFrom(ctx)` liest
  sie im Handler. Ein dort entstandenes Event trägt den Benutzer weiter; Postausgang, erneute Versuche und die Rückgabe aus der
  Dead-Letter-Queue behalten ihn.
- Neu: `messaging.User`, `messaging.UserFrom`, `messaging.Event.User`; in Tests `messagingtest.Received.User` und `HasUser`.
- **Events:** `auth.user_changed.v1` nennt in den Headern den Benutzer, der die Änderung ausgelöst hat. Inhalt und Schema bleiben.
- **Migrationen, Wege:** keine Änderung; der Postausgang speichert den Benutzer in der vorhandenen Spalte `trace`.
- **Umstieg:** Events mit `messaging.NewEvent` und dem Kontext der Anfrage bzw. des Handlers bauen, sonst fehlt der Benutzer.
  Vorhandene Events, auch gespeicherte, gelten weiter als ohne Benutzer.

## v0.11.0

- `postgres`: Der Eintrag eines Aufrufs trägt den Text der Abfrage (`db.query.text`), Werte darin sind durch `?` ersetzt. Damit erscheinen
  Go-Services in der Liste der langsamsten Abfragen des Template (Vorhaben 057 der Workbench).
- **Migrationen, Wege, Events:** keine Änderung. **Umstieg:** nichts zu tun.

## v0.10.0

Datenbankaufrufe und Events sind im Trace vollständig zu sehen (Vorhaben 057 der Workbench).

- Neu: Paket `postgres`. `postgres.Open(ctx, url)` öffnet die Datenbank eines Service und zeichnet jeden Aufruf mit Dauer und
  Adresse der Datenbank auf, einen gescheiterten als Fehler, nie mit Werten der Abfrage. Der Auth-Service nutzt es.
- Events: Das Senden steht im Trace der Anfrage, aus der das Event entstand (bisher in einem eigenen), der Empfang unter dem
  Senden. Der Eintrag des Empfangs nennt den Sender im Attribut `messaging.sender`, auch bei einem erneuten Versuch.
- Tests: `messagingtest.RecordSpans` zeichnet auch in mehreren Tests desselben Programms auf; der Provider bleibt danach
  installiert. Neu: `messagingtest.SpanAttribute`.
- **Umstieg:** Ein Service mit eigener Datenbank ersetzt `pgxpool.New(ctx, url)` samt `Ping` durch `postgres.Open(ctx, url)`,
  sonst fehlen seine Datenbankaufrufe im Trace. Für Auth-Service und Events ist nichts zu tun.
- **Migrationen, Wege, Events:** keine Änderung.

## v0.9.1

- pgx wieder v5.13.0: v5.14.0 war beim Einbau in v0.9.0 erst Stunden alt. Das Gate des Moduls meldet eine neuere Version jetzt
  wie das der Go-Services erst, wenn sie mindestens sieben Tage alt ist.
- **Migrationen, Wege, Events:** keine Änderung. Wer v0.9.0 schon einbindet: nach `go get …@v0.9.1` auch
  `go get github.com/jackc/pgx/v5@v5.13.0`, Go senkt eine Version nicht von selbst.

## v0.9.0

Hinter dem Gateway gilt nur noch das Bearer-Token (Vorhaben 056 der Workbench). Für den Browser ändert sich nichts, offene
Sitzungen gelten weiter.

- Das Gateway reicht das Token im Header `Authorization: Bearer` weiter statt im Cookie. Das Cookie `access_token` erreicht
  keinen Service mehr, andere Cookies bleiben.
- Jeder Service mit `tokencheck`, auch Auth-Service und live-service, nimmt das Token nur aus diesem Header. Steht es nur im
  Cookie: 401; tragen beide eines, gilt der Header (bisher 401 bei zwei verschiedenen).
- Der Auth-Service setzt und löscht kein Cookie mehr, das tut das Gateway.
- Gateway: neue Einstellung `Route.WithoutToken` — das Ziel bekommt kein Token, Anmeldung und Weg-Rollen gelten weiter. Ein Weg
  mit `PassAuthorization` gibt das Token nie weiter.
- Die Übersicht des Gateways nennt bei einem Weg mit `WithoutToken: true` die Ausnahme „kein Token für das Ziel“.
- Code: `tokencheck.CookieName` heißt `gateway.CookieName`; `tokencheck.Cookies` entfällt, das Cookie setzt und löscht nur das
  Gateway. `tokencheck.AddCookie` entfällt, neu ist `tokencheck.SetBearer`. Neu sind auch `tokencheck.TokenBody` und
  `NewTokenBody`, die Antwort von Login und Erneuern.
- Tests mit Broker: `messagingtest.Broker.Setup` löscht seine Queues am Testende (bisher blieben sie liegen und füllten den
  Speicher des Brokers). Neu exportiert: `rabbitmqsetup.ConsumerQueues`, die Queues eines Empfängers für ein Event.
- Der Auth-Service liest `PROJECT_URL` nicht mehr; sie diente nur dem Cookie. Das Gateway braucht sie weiter.

- **Migrationen:** keine.
- **Wege:** `POST /auth/login` und `POST /auth/refresh` des Auth-Service antworten zusätzlich mit `access_token` und
  `expires_in` (Sekunden); mit `POST /auth/logout` setzen und löschen sie kein Cookie mehr. Am Gateway sind alle drei
  unverändert.
- **Events:** keine.

### Umstieg
Gateway, Auth-Service und jeder Service, der das Cookie selbst liest, wechseln **gemeinsam**, in einem Deploy; einen Übergang mit
beidem gibt es nicht.

1. Wege zu fremden Oberflächen (Grafana, RabbitMQ) in der Routentabelle des Gateways bekommen `WithoutToken: true`; mit
   `PassAuthorization: true` ist nichts zu tun.
2. Services, die das Cookie `access_token` selbst lesen (auch in anderen Sprachen), nehmen das Token aus
   `Authorization: Bearer`.
3. Tests: Anfragen an Services mit `tokencheck.SetBearer` statt `tokencheck.AddCookie`; an das Gateway weiter mit dem Cookie
   `gateway.CookieName`.
4. Verträge: Zugang der Services ist der Bearer-Header; Login und Erneuern des Auth-Service nennen die zwei neuen Felder.
5. `PROJECT_URL` kann beim Auth-Service entfallen.

## v0.8.0

Abgebrochene Anfragen, Meldungen von OpenTelemetry, Erneuern und Zeitpunkt im Event (Vorhaben 052 der Workbench).

- Jede Anfrage hat genau eine Logzeile mit ihrer Dauer (`attributes."http.server.request.duration"`, Sekunden) und einen
  Span mit dem Namen ihres Wegs, auch wenn der Client sie abbricht; bisher fehlte beides bei jeder Verbindung des Live-Kanals
  durch das Gateway. Eine abgebrochene Anfrage trägt `client.aborted`.
- Bricht der Client ab, bevor der Service antwortet, steht am Gateway Status 499 in Logzeile und Span, keine Fehlerzeile und
  kein 502 mehr.
- Meldungen von OpenTelemetry selbst (Collector nicht erreichbar) folgen dem Log-Vertrag: `telemetry.failed`, Stufe WARN.
- `observability.SetupTracing` nimmt dafür den Logger als zweites Argument; wer `service.FromEnv`, `gateway.Main` oder den
  Auth-Service nutzt, ändert nichts.

- **Migrationen:** keine.
- **Wege:** `POST /auth/refresh` löscht das Cookie, wenn es mit 401 ablehnt.
- **Events:** `auth.user_changed.v1` trägt zusätzlich `occurred_at` (gleich `changed_at`), im Schema optional.

### Umstieg
Ein Empfänger, der gegen das bisherige Schema prüft (`additionalProperties: false`), lehnt das neue Feld ab: erst das Schema im
Vertrags-Repo und in den Empfängern übernehmen (`go run ./cmd/contracts sync` im Vertrags-Repo), dann den Auth-Service
ausrollen.

## v0.7.1

Der Schritt einer Anfrage im Trace heißt nach Methode und Weg (`GET /bestellungen/{id}` statt `GET`), ohne passenden Weg wie
bisher nur nach der Methode. So lassen sich Endpunkte und Gesundheitsprüfungen unterscheiden (Vorhaben 047 der Workbench).

- **Migrationen:** keine.
- **Wege:** keine.
- **Events:** keine.

## v0.7.0

Dev-Container, Wegwerf-Datenbank, Wegwerf-Broker, Image, Compose-Projekt und Builder tragen die Kennung des Clones im
Namen (`go-service-kit-<kennung>-…`, Kennung: 8 Zeichen sha256 über den Pfad des Clones; `make test-namen`). Zwei Clones
auf einem Host teilen nichts mehr (Vorhaben 044 der Workbench). Werte von der Befehlszeile gehen weiter vor.

- **Migrationen:** keine.
- **Wege:** keine.
- **Events:** keine.

### Umstieg
Einmalig die Reste unter den alten festen Namen entfernen (laufen sie, sonst überspringen):

```sh
docker rm -f go-service-kit-dev go-service-kit-test-db go-service-kit-test-broker
docker network rm go-service-kit-dev_default
docker rmi go-service-kit-build
docker buildx rm bau-go-service-kit
```

Wird ein Clone verschoben, ändert sich seine Kennung; die alten Reste findet `docker ps -a --filter name=go-service-kit-`.

## v0.6.3

`$id` von `auth/events/auth.user_changed.v1.schema.json` ist der eigene Dateiname (`auth.user_changed.v1.schema.json`
statt `events/…`): so löst ein Vertrags-Repo `$ref` relativ zur Schema-Datei auf (my-claude-template 043). Inhalt des
Events unverändert. v0.6.2 änderte nur den Release-Lauf (von Hand).

- **Migrationen:** keine.
- **Wege:** keine.
- **Events:** `auth.user_changed.v1` — nur `$id`, nicht Breaking.

## v0.6.1

Jedes gepushte Tag bekommt ein GitHub-Release (Vorhaben 027): `.github/workflows/release.yml`, Kopie aus dem Template.
Die Bausteine bleiben unverändert.
Abhängigkeit: golang.org/x/crypto 0.62.0.

- **Migrationen:** keine.
- **Wege:** keine.
- **Events:** keine.

## v0.6.0

Start eines Go-Service aus der Umgebung als Baustein, Einstieg des live-service, Übersicht liest die Routentabelle im
Einstieg (Vorhaben 023). Die Bausteine aus `v0.5.0` bleiben unverändert: ein Service mit eigenem Start baut und läuft
mit `v0.6.0` wie bisher.

- **Migrationen:** keine.
- **Wege:**
  - Neues Paket `service`: `service.FromEnv(ctx, getenv, out, roles)` baut aus der Umgebung Logger (Logvertrag),
    Traces, Token-Prüfer (Schlüssel von `AUTH_SERVICE_URL`, Vorgabe `http://auth-service:8080`; Aussteller
    `AUTH_TOKEN_ISSUER`, Vorgabe `auth-service`; höchstens 10 s je Abruf) und die Verbindung zu RabbitMQ (`RABBITMQ_*`);
    `Setup.Close` beendet sie. Die Schlüssel holt `Setup.LoadKeys(ctx)` (nicht `FromEnv`), sobald nichts anderes den
    Start mehr ablehnt. Ohne Schlüssel startet der Service, schreibt `service.keys_missing` und antwortet mit
    Token 503, bis sie da sind. Ein ungültiges Rollen-Set oder eine fehlende bzw. ungültige Angabe hält den Start an;
    die Meldung nennt Rolle bzw. Angabe. `service/servicetest`: Standard-Umgebung, Ersatz-Auth-Service, Tokens.
  - Einstieg des live-service im Paket `live`: `live.Main(live.Project{Roles, Routes})` mit den Befehlen `serve`
    (Vorgabe, auch für jeden anderen Befehl) und `healthcheck`; `live.Run(ctx, getenv, out, p)` startet wie der
    live-service der Vorlage bisher (Live-Events aus `LIVE_EVENTS`, Routentabelle hinter der Token-Prüfung,
    Live-Events aus RabbitMQ, HTTP-Server); ein abgelehnter Start (Live-Event mit fremder Rolle oder ohne Queue,
    abgelehnte oder fehlende Routentabelle) endet, bevor Schlüssel geholt werden. `live.NewHandler(p, verifier, hub,
    logger)` baut den Handler ohne Broker; `live.CheckEvents(events, roles)` prüft die Rollen der Live-Events.
- **Events:** keine Änderung.
- **Übersicht:** die Wege eines Go-Service kommen auch aus einer Routentabelle in seinem Einstieg (`cmd/<service>/`),
  nicht nur unter `internal/app`, auch aus einer Funktion mit Parameter (`routes(hub http.Handler)`).

## v0.5.0

Live-Kanal als Baustein, Stoppen mit offenen Event-Streams, Vertragstest für Event-Streams (Vorhaben 019).

- **Migrationen:** keine.
- **Wege:**
  - Neues Paket `live`: der Live-Kanal eines Service (Server-Sent Events, `text/event-stream`). `live.Hub` ist ein
    `http.Handler` hinter der Token-Prüfung (`tokencheck.Register`, Weg mit den Rollen des Rollen-Sets); ohne Token 401
    als JSON. Der Kanal bekommt die Live-Events des Projekts (`LIVE_EVENTS`, je Event die Rollen), die zur Rolle des
    Tokens passen, als Meldung `event: <name>` / `data: <Inhalt>`; ein Lebenszeichen (Kommentarzeile) gleich nach dem
    Öffnen und spätestens alle 25 s; er endet mit dem Ablauf des Tokens, bei mehr als 64 Meldungen Rückstand und beim
    Stoppen des Servers, auch während er an einer Verbindung hängt, die nichts mehr abnimmt. Name und Rollen einer
    Meldung sind die des abonnierten Live-Events (nicht der Typ des Absenders); der Inhalt geht verdichtet
    (`json.Compact`) in einer `data:`-Zeile. Events von vor dem Start erreicht kein Kanal; Inhalt ohne JSON geht in die Dead-Letter-Queue.
    Der Start bricht ab, wenn ein Live-Event keine Rolle oder eine Rolle außerhalb des Rollen-Sets nennt oder die
    Registry den Service nicht als Empfänger nennt (Meldung nennt Event bzw. Rolle).
  - Gateway: Stoppt es, enden durchgereichte Event-Streams (`text/event-stream`) sofort (hängt das Weiterreichen an einem
    Client, der nichts mehr abnimmt, nach 1 s), gewöhnliche Anfragen laufen
    bis zur Stoppfrist (10 s) zu Ende; ohne länger laufende Anfrage endet es ohne Fehler (bisher hielt ein offener
    Stream den Stopp die volle Frist auf und endete mit Fehler).
  - `server`: jede Anfrage trägt das Stoppsignal des Servers (`server.Stopping(ctx)`); `server.Serve` nimmt Optionen,
    `server.WithStopTimeout(d)` (Vorgabe 10 s); nach Ablauf der Frist schließt `Serve` die übrigen Verbindungen und
    endet mit Fehler (wie bisher mit Fehler; die Verbindungen schloss bisher erst das Ende des Prozesses).
- **Events:** keine Änderung an Events; neu `messaging.Client.CheckQueue` (prüft, ob die eigene Queue eines Events
  besteht).
- **Vertragstest:** `contracttest.API.CheckEventStream(t, route, status, contentType)` prüft eine Antwort, die der
  Vertrag als `text/event-stream` beschreibt, auf Status und Antwortart; die Meldung nennt Weg und Antwortart.

## v0.4.0

Der Link auf den Service-Graph im Einstieg der Übersicht führt über das Gateway (Vorhaben 018, S-037): Grafana liegt
im Template hinter dem Gateway unter `/admin/grafana/` und hat keinen Host-Port mehr.

- **Migrationen:** keine.
- **Wege:** keine Änderung.
- **Events:** keine Änderung.
- **Übersicht:** der Link „Service-Graph in Grafana“ im Einstieg des Umbrella zeigt auf
  `http://127.0.0.1:8080/admin/grafana/explore` (Gateway des Hosts mit dem Vorgabe-Port des Template); der Hinweis nennt
  die Rolle `admin` und den Pfad unter der Projektadresse (`/admin/grafana/`) statt „SSH-Tunnel“ und `GRAFANA_PORT`.

## v0.3.0

Das Gateway prüft die Rolle je Weg und kennt Ausnahmen je Weg (Vorhaben 018). Neue Felder an `gateway.Route`;
eine Routentabelle ohne sie verhält sich wie bisher, bis auf `X-Forwarded-Prefix`, Herkunft bei Upgrade-Anfragen und
den gestreamten Inhalt.

- **Migrationen:** keine.
- **Wege:**
  - Gateway, Weg-Rollen (`Route.Roles`): ein gültiges Token einer anderen Rolle bekommt 403 `{"error": "forbidden"}`,
    kein Service wird erreicht; nach dem Erneuern entscheidet die Rolle des neuen Tokens (403, das neue Token wird
    trotzdem als Cookie gesetzt). Ohne Weg-Rollen wie bisher. Eine Weg-Rolle außerhalb des Rollen-Sets oder ein
    öffentlicher Weg mit Weg-Rollen hält den Start an.
  - Gateway, Präfix-Wege (`Route.StripPrefix`): der Service erhält den Pfad ohne das Präfix (genau das Präfix: `/`) und
    `X-Forwarded-Prefix` mit dem Präfix; ein Präfix-Weg ohne abschließenden `/`, mit Host, mit Platzhalter oder nur `/`
    hält den Start an.
  - Gateway: einen `X-Forwarded-Prefix` des Clients erhält kein Service mehr, an keinem Weg (bisher durchgereicht).
  - Gateway: ein prozent-kodierter Schrägstrich (`%2F`) in einem Abschnitt geht kodiert an den Service, auch an einem
    Präfix-Weg (bisher 404); was dekodiert `.` oder `..` ergibt oder zu einem
    anderen Weg führt als der gesendete Pfad, ist 404. Der Router der Services bleibt bei 404
    (`jsonhttp.ServeMux.EncodedSlashes`, nur im Gateway gesetzt).
  - Gateway, Upgrade-Anfragen (WebSocket): nur mit der Projektadresse als `Origin`, auch an öffentlichen Wegen; sonst
    403 `{"error": "origin_not_allowed"}` (bisher ohne Prüfung durchgereicht). Token und Weg-Rollen wie bei jeder
    Anfrage; die umgestellte Verbindung bleibt offen wie bisher.
  - Gateway, Grenze je Weg (`Route.MaxBodyBytes`, Vorgabe die Grenze des Gateways, 1 MiB): der Inhalt geht gestreamt
    an den Service statt ganz gepuffert. Angegebene Länge über der Grenze: 413 vorab wie bisher; ohne Länge: 413,
    solange der Service nicht geantwortet hat. Ein Inhalt, den der Client nicht vollständig liefert, endet weiter mit
    400 `{"error": "body_unreadable"}`.
  - Gateway, Lesezeit je Weg (`Route.ReadTimeout`, Vorgabe die Lesezeit des Servers, 15 s); der Kopf bleibt bei 10 s.
  - Gateway, `Authorization` je Weg (`Route.PassAuthorization`, Vorgabe aus: der Header wird wie bisher entfernt).
  - Eine Grenze oder Lesezeit ≤ 0 an einem Weg hält den Start an; jede Meldung nennt Weg und Einstellung.
- **Events:** keine Änderung.
- **Übersicht:** die Wege-Tabelle des Gateways nennt als Zugang „öffentlich“, „Token“ oder die Weg-Rollen (nicht
  lesbar: „Lücke: Rollen nicht lesbar“) und in der neuen Spalte *Ausnahmen* Präfix, Grenze, Lesezeit und
  durchgereichtes `Authorization`.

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
