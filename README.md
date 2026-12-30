# go-service-kit

Versioniertes Go-Modul `github.com/ingogascher/go-service-kit`: API-Gateway, Auth-Service und die Go-Bausteine der
Microservice-Projekte aus `my-claude-template`. Ein Projekt bindet es per `go get` in einer Version `vX.Y.Z` ein und
verdrahtet nur noch: Konfiguration, Routentabelle, Rollen-Set und seine Erweiterungen. Lizenz: MIT (`LICENSE`).

## Pakete

| Paket | Inhalt |
|---|---|
| `gateway` | API-Gateway: Weiterleiten nach Routentabelle, Token-Prüfung, Rolle je Weg, Erneuern, Herkunft, Präfix-Wege, WebSocket, Grenze und Lesezeit je Weg, Client-Adresse; `gateway.Main(gateway.Project{…})` |
| `auth` | Auth-Service: Login, Erneuern, Logout, eigener Benutzer, Passwort, Startpasswort, Benutzerverwaltung samt Löschen, Testpersonen, Benutzer-Events; `auth.Main(auth.Options{…})` |
| `auth/events` | eingebettete Event-Schemas `auth.user_changed.v1` und `auth.user_deleted.v1` mit Beispielen und Gegenbeispielen |
| `contracts`, `cmd/contracts` | schreibt die Events des Moduls in die Registry eines Vertrags-Repos (`sync`) bzw. vergleicht (`check`) |
| `tokencheck` | Token-Prüfung, Routentabelle der Services (`Register`), Rollen-Set; `tokencheck/tokentest` für Tests |
| `messaging`, `rabbitmqsetup`, `cmd/rabbitmq-setup` | Events über RabbitMQ: Outbox, Empfang, Aufbau aus der Registry |
| `database` | Datenbank eines Service über das ORM (GORM): öffnen (`database.Open`), Basistyp der Repositories, Migrationen in Go; `database/databasetest` für Tests: *Datenbank* |
| `cmd/policy` | prüft im Gate: Datenbank nur über das ORM und nur in Repositories: *Datenbank* |
| `live` | Live-Kanal: Meldungen an angemeldete Browser als Server-Sent Events, Live-Events mit Rollen aus `LIVE_EVENTS`; Einstieg des live-service `live.Main(live.Project{…})` |
| `staticapp`, `cmd/static-app` | liefert eine gebaute Single-Page-App aus: *Eine gebaute App ausliefern* |
| `service` | Start eines Go-Service aus der Umgebung: Logs, Traces, Token-Prüfung mit den Schlüsseln des Auth-Service, Verbindung zu RabbitMQ; `service.FromEnv(…)`, dann `Setup.LoadKeys(ctx)`; `service/servicetest` für Tests |
| `overview`, `cmd/overview` | Generator der Übersicht unter `docs/overview/` und des Abdeckungsberichts; liest die Routentabelle eines Service unter `internal/app` und in seinem Einstieg (`cmd/<service>/`) |
| `server`, `jsonhttp`, `observability`, `clientaddr`, `contracttest` | HTTP-Server, JSON-Antworten, Logs und Traces, Client-Adresse, Vertragstests |

Werkzeuge laufen als Befehle des Moduls, z. B. `go run github.com/ingogascher/go-service-kit/cmd/overview` (in einem
Go-Repo mit der Version aus `go.mod`, sonst mit `@vX.Y.Z`).

## Antworten von Gateway und Router

- **Header des Gateways:** jede Antwort trägt `X-Content-Type-Options: nosniff` und `Referrer-Policy: no-referrer` —
  auch eine des Service; setzt der Service einen anderen Wert, gilt der des Gateways. `Cache-Control: no-store` trägt
  jede Antwort des Gateways selbst (Fehler, unbekannter Weg, Health) und jede Antwort eines Service ohne eigenen
  `Cache-Control`. Gibt der Service `Cache-Control` mit einem Wert an (z. B. `max-age=60` für cachebare Inhalte),
  bleibt sein Wert stehen, auch bei einer Fehlerantwort; ein leerer Wert zählt nicht. Alle anderen Header reicht das
  Gateway unverändert weiter.
- **Herkunft:** zustandsändernde Anfragen und WebSocket-Verbindungen nimmt das Gateway nur von `PROJECT_URL` an, dazu von den Adressen in
  `GATEWAY_ADDITIONAL_ORIGINS` (durch Komma getrennt, Schema, Host und Port genau wie im Browser), etwa der alten während eines Umzugs. Das
  Compose des Gateways muss die Variable durchreichen. Die Cookies richten sich allein nach `PROJECT_URL`: Ist sie `https`, geht die Anmeldung
  unter einer weiteren `http`-Adresse nicht. Beim Umzug auf `https`
  gehört darum die neue Adresse in `PROJECT_URL` und die alte in die Liste, sonst fehlt dem Cookie Secure. Nach dem Umzug den Eintrag wieder entfernen.
- **Unnormalisierte Pfade:** der Router des Moduls (`jsonhttp.NewServeMux`, in Gateway, Auth-Service und jedem Service)
  antwortet auf einen Pfad mit leerem Abschnitt (`//`), einem Abschnitt `.` oder `..` (auch prozent-kodiert) oder auf
  die Wurzel eines Teilbaums ohne Schrägstrich (`/notizen` zu `GET /notizen/`) mit 404 `{"error": "not_found"}` statt
  mit einer Weiterleitung; kein Weg läuft. Nennt die Routentabelle den Pfad ohne Schrägstrich selbst, wird er bedient.
  Im Gateway (`jsonhttp.ServeMux.EncodedSlashes`) zählt ein prozent-kodierter Schrägstrich (`%2F`) in einem Abschnitt
  nicht als leerer Abschnitt: der Pfad geht kodiert an den Service (RabbitMQ nennt seinen Standard-vhost `%2F`); ergibt
  das Dekodieren `.` oder `..` als Teil (`%2E%2E%2Fa`), bleibt es 404; führt der dekodierte Pfad zu einem
  anderen Weg als der gesendete (`/svc/admin%2Fx` bei den Wegen `/svc/` und `/svc/admin/`), ebenfalls 404 — sonst wählte
  das Gateway einen Weg ohne die Weg-Rollen, die ein Service mit eigener Dekodierung meint. Ein Abschnitt, der nur `%2F` ist, an einem Weg
  mit Platzhalter (`/rq/{vhost}/{name}`, Anfrage `/rq/%2F/q`) ist darum 404 — solche Pfade über einen Präfix-Weg führen. Der Router der Services
  bleibt dabei: `%2F` ist dort 404.
- **Auth-Service:** ein Inhalt mit einem Feld, das der Vertrag des Wegs nicht nennt (auch in anderer Groß- und
  Kleinschreibung), ist 400 `{"error": "invalid_request"}`; nichts ändert sich, ein Login zählt nicht als Fehlversuch.
  Jede Antwort 429 der Login-Bremse (Login, eigenes Passwort) trägt `Retry-After` mit den Sekunden bis zur Freigabe.

## Token hinter dem Gateway

- **Regel:** Das Cookie `access_token` gibt es nur zwischen Browser und Gateway. Dahinter trägt jede Anfrage das Token im
  Header `Authorization: Bearer <Token>`; kein Service liest oder setzt ein Cookie dafür, auch nicht der Auth-Service.
  Andere Cookies reicht das Gateway unverändert weiter.
- **Gateway:** Es nimmt vom Client nur das Cookie; ein `Authorization`-Header des Clients meldet niemanden an und wird durch
  das Token ersetzt. Ein öffentlicher Weg bekommt kein Token, ausgenommen Erneuern und Logout des Auth-Service: Sie bekommen
  das aus dem Cookie, auch ein abgelaufenes. Ausnahmen je Weg: *Wege des Gateways*, `WithoutToken`.
- **Auth-Service:** Login und Erneuern antworten mit `user_id`, `name`, `role`, `must_change_password`, `access_token` und `expires_in`
  (Restlaufzeit in Sekunden). Diese Antwort ist intern: Das Gateway setzt daraus das Cookie (HttpOnly, SameSite=Lax, Secure
  bei https, gilt bis Ablauf + Leerlaufzeit) und gibt dem Browser nur `user_id`, `name`, `role` und `must_change_password`. Fehlt Token oder Ablauf,
  antwortet es 502, beim stillen Erneuern 503, und das Cookie bleibt. Es löscht das Cookie nach einem Logout und wenn der
  Erneuern-Weg mit 401 antwortet.
- **Services:** `tokencheck.Register` und `RequireRoles` nehmen das Token nur aus dem Bearer-Header; steht es nur im Cookie,
  ist die Antwort 401.
- **Aufruf ohne Browser** (im Netz des Projekts oder an einem Dev-Port, am Gateway vorbei):

```sh
TOKEN=$(curl -s http://auth-service:8080/auth/login -H 'Content-Type: application/json' \
  -d '{"name": "anna", "password": "…"}' | jq -r .access_token)
curl http://<service>:8080/<weg> -H "Authorization: Bearer $TOKEN"
```

  In Tests setzt `tokencheck.SetBearer(r, token)` den Header einer Anfrage an einen Service; eine Anfrage an das Gateway
  trägt das Token im Cookie `gateway.CookieName`.

## Eine gebaute App ausliefern

`static-app` ist der ganze Webserver einer Oberfläche. Das Image der App baut ihn in einer Stufe mit Go und übernimmt nur das
Programm und die gebauten Dateien:

```dockerfile
RUN CGO_ENABLED=0 GOBIN=/out go install -trimpath -ldflags="-s -w" github.com/ingogascher/go-service-kit/cmd/static-app@vX.Y.Z
```

| Variable | Bedeutung | Vorgabe |
|---|---|---|
| `STATIC_APP_DIR` | Ordner mit der gebauten App; ohne `index.html` darin startet er nicht | `/srv/app` |
| `STATIC_APP_NOT_PAGES` | Wege, die mit allem darunter nie die Seite der App bekommen, durch Komma getrennt: `/api,/auth` | keine |
| `STATIC_APP_MEDIA_HOSTS` | Hosts, von denen der Browser außerdem Ton und Video laden darf, sonst nichts; nur über https, durch Komma getrennt: `video.example.org` | keine |
| `LISTEN_ADDRESS` | Adresse des Servers | `:8080` |

Dazu `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` und `OTEL_EXPORTER_OTLP_ENDPOINT` wie bei jedem Service. `static-app healthcheck`
fragt den eigenen Weg `/healthz` ab, für die Gesundheitsprüfung des Containers.

- Ein Weg ohne Endung ist eine Seite und bekommt `index.html`; ein Weg mit Endung ist eine Datei, fehlt sie, ist die Antwort 404.
- Dateien mit Prüfsumme im Namen, wie sie Angular baut (`main-5XKQ2ABC.js`), darf der Browser dauerhaft speichern; alle anderen
  prüft er bei jedem Aufruf neu.
- Die App liegt im Speicher; neue Dateien gelten nach einem Neustart.
- Die `Content-Security-Policy` erlaubt nur die eigene Adresse, dazu Stile in der Seite (Angular fügt die Stile seiner Komponenten
  so ein) und `data:`-Bilder; Skripte in der Seite sind gesperrt.

## Erweiterungspunkte

Jeder Punkt hat eine Vorgabe; ein Fehler in der Angabe hält die Komponente beim Start an, die Meldung nennt die Stelle.

### Rollen-Set (`auth.Options.Roles`, `gateway.Project.Roles`, `tokencheck.Config.Roles`)
- **Vorgabe:** `admin`, `user`, `guest`.
- Rollennamen: `a–z`, `0–9`, `_`, beginnend mit einem Buchstaben, keiner doppelt; sonst startet Gateway, Auth-Service
  bzw. Service nicht, die Meldung nennt den Namen. Der Auth-Service braucht `admin` (Benutzerverwaltung).
- Ein Token mit einer Rolle außerhalb des Sets ist ungültig (401). Hat ein Benutzer in der Datenbank eine Rolle
  außerhalb des Sets, startet der Auth-Service nicht; die Meldung nennt die Rolle, keinen Benutzer.
- Jede Komponente bekommt dasselbe Set. Das Gateway entscheidet nach der Rolle nur an Wegen mit Weg-Rollen
  (*Wege des Gateways*).

### Routentabelle (`gateway.Project.Routes`, `[]tokencheck.Route`)
- Ein Weg ist öffentlich (`Public: true`, ohne Token-Prüfung) oder nennt Rollen; ohne Angabe, mit beidem, mit einer
  Rolle außerhalb des Sets oder doppelt: `Register` gibt einen Fehler mit dem Weg, der Service startet nicht.
- Gateway: ein Weg ohne Methode, Pfad oder Ziel-Service, ein doppelter Weg (Methode und Pfad) oder ein Ziel-Service
  ohne gültige Adresse mit Host (`<NAME>_URL`) hält den Start an; die Meldung nennt den Weg bzw. den Service. Rollen,
  Präfix und Ausnahmen je Weg: *Wege des Gateways*.

### Wege des Gateways (`gateway.Route`)
Jeder Weg hat Methode, Pfad (Syntax von `http.ServeMux`; ein abschließender `/` deckt den Teilbaum) und Ziel-Service;
die übrigen Felder sind Ausnahmen mit Vorgabe. Jeder Fehler in einer Angabe hält das Gateway beim Start an, die
Meldung nennt den Weg und die Einstellung.

- **Zugang:** `Public: true` — ohne Token. Ohne Angabe ein angemeldeter Weg: jede Rolle des Rollen-Sets mit gültigem
  Token. `Roles: []tokencheck.Role{…}` — Weg-Rollen, eine davon genügt: ein gültiges Token einer anderen Rolle bekommt
  403 `{"error": "forbidden"}`, ohne gültiges Token wie am angemeldeten Weg (401 bzw. Erneuern). Wird das Token
  erneuert, entscheidet die Rolle des neuen; ist sie keine der Weg-Rollen, kommt 403, und das neue Token wird
  trotzdem als Cookie gesetzt. Eine Weg-Rolle außerhalb des Rollen-Sets oder ein öffentlicher Weg mit Weg-Rollen hält
  den Start an. Regel: Das Gateway prüft die Rolle, wo eine Rolle bzw. feste Gruppe für den ganzen Weg entscheidet;
  behandelt ein Service Rollen auf demselben Weg unterschiedlich oder braucht er Daten des Benutzers, prüft er das
  Token selbst, und sein Weg bleibt angemeldet.
- **Präfix-Weg** (`StripPrefix: true`, **Vorgabe:** aus): der Service erhält den Pfad ohne den Pfad des Wegs
  (`/admin/doku/a?q=1` an `GET /admin/doku/` → `/a?q=1`; genau das Präfix → `/`), die Query bleibt, und
  `X-Forwarded-Prefix` nennt das abgeschnittene Präfix (`/admin/doku`). Ein Präfix-Weg muss ein fester Teilbaum sein (Pfad
  beginnt und endet auf `/`, ohne Host, ohne Platzhalter `{…}`, nicht nur `/`), sonst startet das Gateway nicht. Einen `X-Forwarded-Prefix` des Clients erhält kein Service, an
  keinem Weg. Ohne `StripPrefix` gehen Pfad und Query unverändert weiter.
- **Upgrade-Anfragen (WebSocket):** das Gateway reicht sie an den Service durch; die umgestellte Verbindung bleibt
  offen, solange Client und Service sie halten, auch über die Lesezeit hinaus. Angenommen wird sie nur mit der
  Projektadresse als `Origin` — auch an einem öffentlichen Weg; fremde oder fehlende Herkunft: 403
  `{"error": "origin_not_allowed"}`. Token und Weg-Rollen prüft das Gateway wie bei jeder Anfrage an den Weg.
- **Grenze für den Inhalt** (`MaxBodyBytes: new(int64(256 << 20))`, **Vorgabe:** nil — die Grenze des Gateways,
  `GATEWAY_MAX_BODY_BYTES`, 1 MiB): der Inhalt geht gestreamt an den Service, das Gateway hält ihn nicht im Speicher.
  Nennt die Anfrage eine größere Länge: 413 `{"error": "body_too_large"}`, kein Service wird erreicht. Ohne Länge
  (stückweise) und über der Grenze: 413, solange der Service noch nicht geantwortet hat; der Service erhält keinen
  vollständigen Inhalt. Eine Grenze ≤ 0 hält den Start an.
- **Lesezeit** (`ReadTimeout: new(5 * time.Minute)`, **Vorgabe:** nil — die Lesezeit des Servers, 15 s für Kopf und
  Inhalt): so lange darf der Inhalt einer Anfrage an den Weg brauchen. Braucht er länger, endet die Anfrage mit einem
  Fehler (400 `{"error": "body_unreadable"}`, sofern die Verbindung noch eine Antwort annimmt), der Service erhält
  keinen vollständigen Inhalt. Der Kopf muss weiter binnen 10 s ankommen. Eine Lesezeit ≤ 0 hält den Start an. Der
  Inhalt geht gestreamt weiter, also liest der Ziel-Service genauso lange: ein Service mit `server.New` (15 s) verlängert
  dafür im Handler des Wegs seine eigene Frist (`http.NewResponseController(w).SetReadDeadline(…)`), sonst bricht er ab
  und das Gateway antwortet 502.
- **Kein Token für das Ziel** (`WithoutToken: true`, **Vorgabe:** aus — das Ziel bekommt das Token im Bearer-Header):
  Anmeldung und Weg-Rollen prüft das Gateway trotzdem. Für Wege zu einer Oberfläche, deren Code das Projekt nicht ändert
  (z. B. Grafana): Sie braucht das Token nicht und könnte es als eigenes deuten.
- **`Authorization` durchreichen** (`PassAuthorization: true`, **Vorgabe:** aus — das Gateway ersetzt oder entfernt den Header):
  der `Authorization`-Header des Clients erreicht den Service (z. B. die Basic-Anmeldung der RabbitMQ-Oberfläche);
  das Token des Gateways bekommt er nicht, auch ohne `WithoutToken`. Schickt der Client keinen Header, bekommt der Service
  keinen.
- **Event-Streams** (`text/event-stream`): das Gateway reicht jede Zeile sofort weiter; der Stream bleibt offen über
  Lesezeit und Leerlauf hinaus. Stoppt das Gateway, enden durchgereichte Event-Streams sofort (der Client bekommt ein
  vollständiges Ende und verbindet neu); hängt das Weiterreichen an einem Client, der nichts mehr abnimmt, bricht es
  1 s nach dem Stopp ab. Gewöhnliche Anfragen laufen bis zur Stoppfrist (10 s) zu Ende; läuft eine länger, wird sie
  mit Ablauf der Frist abgebrochen und das Gateway endet mit Fehler. Der Ziel-Service beendet seine Streams
  beim eigenen Stopp über `server.Stopping(ctx)` (Live-Kanal: von selbst).

### Start aus der Umgebung (`service.FromEnv`, `Setup.LoadKeys`)
Ein eigener Go-Service eines Projekts baut seinen Start nicht selbst: er gibt nur sein Rollen-Set an, seine Wege,
Empfänger und Befehle bleiben seine eigenen.

```go
setup, err := service.FromEnv(ctx, os.Getenv, os.Stdout, roles) // roles nil: admin, user, guest
if err != nil {
	return err
}
defer setup.Close()                                          // Verbindung zu RabbitMQ, Traces
setup.LoadKeys(ctx)                                          // Schlüssel des Auth-Service (service.keys_missing)
setup.Messaging.Subscribe(event, handler)                    // eigene Empfänger
h, err := app.NewHandler(setup.Verifier, setup.Logger)       // eigene Routentabelle hinter tokencheck.Register
return server.Serve(ctx, setup.Logger, server.ListenAddress(os.Getenv), h)
```

- **Logs und Traces:** nach dem Logvertrag auf `out`; `OTEL_SERVICE_NAME` und `OTEL_RESOURCE_ATTRIBUTES`
  (`deployment.environment.name`) sind Pflicht, Traces nach den `OTEL_*`-Variablen.
- **RabbitMQ:** `RABBITMQ_URL`, `RABBITMQ_USER`, `RABBITMQ_PASSWORD` (Pflicht), `RABBITMQ_RETRY_INTERVAL` (optional);
  die Verbindung entsteht im Hintergrund, der Start wartet nicht auf sie.
- **Token-Prüfung:** Schlüssel von `AUTH_SERVICE_URL` (Vorgabe `http://auth-service:8080`, Weg
  `/.well-known/jwks.json`, höchstens 10 s), nur Tokens des Ausstellers `AUTH_TOKEN_ISSUER` (Vorgabe `auth-service`)
  mit einer Rolle des Rollen-Sets. `FromEnv` holt die Schlüssel nicht; das tut `setup.LoadKeys(ctx)`, sobald nichts
  anderes den Start mehr ablehnen kann (meist direkt nach `FromEnv`). Lassen sich die Schlüssel nicht holen, startet
  der Service trotzdem, schreibt die Logzeile `service.keys_missing` und beantwortet eine Anfrage mit Token an einen
  angemeldeten Weg mit 503, bis sie geholt sind (ohne Token 401).
- **Kein Start:** ein Rollen-Set mit einem Namen, der kein Rollenname ist, oder einer Rolle doppelt; eine fehlende
  oder ungültige Angabe oben. Die Meldung nennt Rolle bzw. Angabe.
- **Tests:** `service/servicetest` bringt die Standard-Umgebung (`Standard`), einen Ersatz-Auth-Service mit dem
  Schlüssel `K1` aus `tokentest` und Tokens der Standard-Benutzer, ausgestellt jetzt.

### Datenbank (`database`)
Der Auth-Service und jeder andere Go-Service greifen nur über das ORM [GORM](https://gorm.io) auf ihre Datenbank zu. Welche läuft, sagt allein die
Adresse.

```go
db, err := database.Open(ctx, os.Getenv("DATABASE_URL")) // postgresql://… oder sqlite:<datei>
defer database.Close(db)

type NoteRepository struct{ database.Repository[Note, noteRow, string] }

func NewNoteRepository(db *gorm.DB) NoteRepository {
	return NoteRepository{database.NewRepository[Note, noteRow, string](db, toRow, toNote)}
}
```

- **Repository:** Nur Dateien `repository.go` oder `*_repository.go` bauen Abfragen und kennen Tabellenklassen. Der eingebettete Basistyp bringt mit:
  `ByKey`, `ByValues` (mehrere Treffer sind ein Fehler), `All`, `Save` (neu oder ersetzt die ganze Zeile), `Delete`; `One` und `List` für eigene
  Abfragen. Heraus kommen Datenobjekte, nie Tabellenklassen. Nichts gefunden ist kein Fehler.
- **Transaktion:** Sie beginnt im Ablauf (`db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { … })`); die Repositories darin bekommen `tx`. Ein Event
  gehört mit hinein: `outbox.Add(ctx, tx, event)`. Seine Tabelle legt `messaging.CreateOutboxTable(tx)` in einer Migration an.
- **Grenze:** Eine Abfrage bricht nach 3 Sekunden mit einem Fehler ab, auch beim Warten auf eine Sperre, ebenso der Aufbau einer Verbindung. Der Wert ist fest.
  Der Auth-Service antwortet dann mit 503 (Fehler im Hook: 500); ein eigener Service beantwortet den Fehler selbst, am besten ebenso. Für die Abfragen einer Migration gilt die Grenze nicht; SQLite hat keine.
  Postgres setzt sie selbst durch: Verstummt der Server mitten in einer Abfrage oder sind alle zehn Verbindungen belegt, kann es länger dauern.
- **Migrationen** sind Go-Code (`database.Migration{ID, Up}`) in `migrations.go` oder einem Ordner `migrations`. `database.Migrate(ctx, db, sätze…)` wendet
  jede einmal an, samt Eintrag in der Buchhaltung ihres Satzes in einer Transaktion. Eine angewendete ändert sich nie; kein `AutoMigrate` auf
  vorhandenen Tabellen, es gleicht Spaltentypen an.
- **Tests:** `databasetest.Empty(t, databasetest.URL(t))` ist eine leere Datenbank, ohne `TEST_DATABASE_URL` eine SQLite-Datei, sonst die Wegwerf-Datenbank
  von dort. Was nur Postgres zeigen kann, beginnt mit `databasetest.OnlyPostgres(t, "<Grund>")`.
- **Gate:** `go run github.com/ingogascher/go-service-kit/cmd/policy` lehnt SQL als Text, alles für nur eine Datenbank, den direkten Weg zum Treiber und
  Abfragen außerhalb von Repositories ab, auch in Tests, und nennt Datei und Zeile. Einmalig im Repo: `go get -tool
  github.com/ingogascher/go-service-kit/cmd/policy@vX.Y.Z`. Eine Ausnahme steht am Ende ihrer Zeile: `// policy: allow — <Grund>`.

**Im Trace** (Postgres):

- **Eintrag je Aufruf** (Abfrage, neue Verbindung) mit Dauer, im Trace des übergebenen Kontexts: also den
  Kontext der Anfrage bzw. des Handlers durchreichen. Ein Aufruf ohne Anfrage steht in einem eigenen Trace ohne Eltern.
- **Attribute:** `db.system.name` (`postgresql`), `db.namespace`, `server.address`, `server.port`, `db.operation.name` (`SELECT`,
  `INSERT`, `CONNECT` …). Der Name des Eintrags ist Operation und Datenbank (`SELECT auth`).
- **Gescheitert:** Der Eintrag ist als Fehler markiert, `error.type` nennt den SQLSTATE (dann auch
  `db.response.status_code`) oder, ohne Antwort von Postgres, die Art des Fehlers.
- **Text der Abfrage** (`db.query.text`): mit Platzhaltern, Parameter bleiben `$1`, Texte und Zahlen darin werden `?`, Kommentare fallen weg. Bleibt danach ein
  Anführungszeichen oder `$$` übrig, fehlt der Text.
- **Keine Werte:** Parameter und Fehlermeldung (Postgres nennt darin Werte) stehen nicht im Eintrag.

### Events im Trace (`messaging`)
- **Senden** steht im Trace der Anfrage, aus der das Event entstand (`messaging.NewEvent(ctx, …)` merkt ihn, auch über den
  Postausgang), ohne Anfrage in einem neuen Trace. Jeder **Empfang** steht unter dem Senden.
- **Sender:** Der Eintrag des Empfangs nennt ihn im Attribut `messaging.sender`, aus der `user_id` der Nachricht, die RabbitMQ
  gegen den angemeldeten Benutzer prüft. Ein erneuter Versuch behält Trace und Sender (Header `x-sender` in der
  Wartewarteschlange des Empfängers). Fehlt die `user_id`, fehlt das Attribut.

### Benutzer im Event (`messaging.UserFrom`)
Ein Event nennt neben dem Inhalt, wer es ausgelöst hat: Benutzer-ID und Rolle aus dem geprüften Token, nie das Token oder den Namen.

```go
e, err := messaging.NewEvent(r.Context(), "konto.angelegt.v1", payload) // Absender: Kontext der Anfrage

func handle(ctx context.Context, d messaging.Delivery) error {          // Empfänger
	user, ok := messaging.UserFrom(ctx)                                  // ok ist false: kein Benutzer
	…
}
```

- **Was der Service tut:** Er baut jedes Event mit `messaging.NewEvent` und reicht dafür den Kontext der Anfrage bzw. des Handlers
  durch. Mit einem anderen Kontext oder einem von Hand gebauten `messaging.Event` fehlt der Benutzer.
- **Absender:** Der Benutzer kommt aus `tokencheck.IdentityFrom(ctx)`, also nur an einem Weg mit Rollen in der Routentabelle. An
  einem öffentlichen Weg, ohne Anfrage oder wenn nur das Gateway das Token prüft, trägt das Event keinen.
- **Empfänger:** Ein Event, das im Handler mit dessen Kontext entsteht, trägt den Benutzer weiter, ebenso trägt es keinen, wenn das
  empfangene keinen hat. Das Recht prüft der Empfänger selbst anhand der Rolle; ohne Benutzer fehlt es.
  Ausnahme sind die Events des Auth-Service: Ist der Admin inzwischen gelöscht, kommen sie ohne Benutzer an und gelten trotzdem.
- **Bleibt gleich** im Postausgang, bei jedem erneuten Versuch und nach der Rückgabe aus der Dead-Letter-Queue, auch wenn das Token
  inzwischen abgelaufen ist. Es gilt die Rolle beim Auslösen.
- **Form:** zwei Header der Nachricht, `x-user-id` (UUID) und `x-user-role` (Rollenname), beide als Text. Ohne Benutzer fehlen beide;
  fehlt einer, gilt das Event als ohne Benutzer. Im Postausgang stehen sie unter denselben Namen in der Spalte `trace`. Die
  `user_id` der Nachricht (AMQP) ist etwas anderes: der sendende Service.
- **Logs und Traces** des Moduls nennen den Benutzer nicht.

### Einstieg des live-service (`live.Main`, `live.Project`)
Ein live-service eines Projekts ist nur sein Einstieg mit Rollen-Set und Routentabelle — wie Gateway und Auth-Service:

```go
func main() { live.Main(live.Project{Roles: tokencheck.AllRoles, Routes: routes}) }

// routes ist die Routentabelle: der Live-Kanal für jede Rolle. Die Übersicht liest sie (make docs).
func routes(hub http.Handler) []tokencheck.Route {
	return []tokencheck.Route{
		{Pattern: "GET /live/events", Roles: tokencheck.AllRoles, Handler: hub},
	}
}
```

- **Befehle:** `healthcheck` fragt `GET /healthz` unter `LISTEN_ADDRESS` (Exit-Code 0 bei 200, sonst 1); ohne Befehl
  und mit jedem anderen startet der Service (`serve`).
- **Start:** `live.Run(ctx, getenv, out, p)` — die Live-Events aus `LIVE_EVENTS` (*Live-Kanal*, Rollen geprüft mit
  `live.CheckEvents`), der Start aus der Umgebung (oben), die Routentabelle hinter der Token-Prüfung, die Live-Events
  aus RabbitMQ, dann die Schlüssel des Auth-Service (`Setup.LoadKeys`) und der HTTP-Server unter `LISTEN_ADDRESS`
  (Vorgabe `:8080`). Ein Live-Event ohne Rolle oder mit einer Rolle außerhalb des Rollen-Sets, ein Projekt ohne
  Routentabelle, eine abgelehnte Routentabelle (*Routentabelle*) oder ein Live-Event ohne Queue des Service hält den
  Start an, bevor Schlüssel geholt werden (keine Logzeile `service.keys_missing`); die Meldung nennt Event bzw. Weg.
- **Tests ohne Broker:** `live.NewHandler(p, verifier, hub, logger)` baut den Handler des Service aus Projekt,
  Token-Prüfer, Hub und Logger.
- **Übersicht:** die Routentabelle steht im Einstieg (`cmd/<service>/`) als Funktion, die ein `[]tokencheck.Route`-Literal
  zurückgibt; die Übersicht des Service liest sie dort wie unter `internal/app`.

### Live-Kanal (`live.Hub`, Umgebung `LIVE_EVENTS`)
Ein Service, über den angemeldete Browser Meldungen bekommen, ohne zu fragen (Server-Sent Events). Der Einstieg des
live-service (oben) verdrahtet ihn fertig; wer ihn in einem eigenen Service nutzt, verdrahtet nur:

```go
events, err := live.EventsFromEnv(os.Getenv)            // LIVE_EVENTS
hub, err := live.New(live.Config{Events: events, Roles: roles, Logger: logger})
mux := jsonhttp.NewServeMux()
err = tokencheck.Register(mux, verifier, []tokencheck.Route{
	{Pattern: "GET /live/events", Roles: tokencheck.AllRoles, Handler: hub},
})
client := messaging.Connect(ctx, rabbitCfg)
err = hub.Start(ctx, client)                            // prüft die Registry, abonniert die Live-Events
err = server.Serve(ctx, logger, server.ListenAddress(os.Getenv), observability.Middleware(logger, mux))
```

- **Einstellung `LIVE_EVENTS`:** Einträge `<event>=<rolle>,<rolle>`, getrennt mit `;`, z. B.
  `auth.user_changed.v1=admin; konto.angelegt.v1=admin,user`. Leer: kein Live-Event, die Kanäle bekommen nur
  Lebenszeichen. Ein Event ohne Rolle, eine Rolle außerhalb des Rollen-Sets oder ein Event, für das die Registry den
  Service nicht als Empfänger nennt (`Start`), hält den Start an; die Meldung nennt Event bzw. Rolle. Jedes Live-Event
  braucht darum einen Eintrag des Service unter `consumers:` in der Registry.
- **Kanal:** `200 text/event-stream`, `Cache-Control: no-cache`, `X-Accel-Buffering: no`. Gleich nach dem Öffnen und
  spätestens alle 25 s ohne Meldung kommt ein Lebenszeichen (Kommentarzeile `: …`). Eine Meldung ist
  `event: <name des Events>` und `data: <Inhalt des Events>` (ohne `id:`; nichts wird nachgeliefert); Name und Rollen
  sind die des abonnierten Live-Events, nicht der Typ, den der Absender angibt; der Inhalt geht verdichtet
  (`json.Compact`, ohne Leerraum zwischen den Elementen) in einer Zeile. Sie geht binnen 1 s an jeden offenen Kanal,
  dessen Token eine der Rollen des Events trägt. Ohne gültiges Token 401 als JSON.
- **Ende:** mit Ablauf des Tokens, mit dem der Kanal geöffnet wurde (der Browser verbindet neu, das Gateway erneuert das
  Token); wenn die Verbindung mehr als 64 Meldungen nicht abgenommen hat (nur dieser Kanal); beim Stoppen des Servers
  (`server.Serve` endet dann ohne Fehler vor der Stoppfrist). Stopp und Token-Ablauf beenden den Kanal auch, wenn er
  gerade an einer Verbindung hängt, die nichts mehr abnimmt (Schreibfrist jetzt).
- **Events:** von vor dem Start des Service erreichen keinen Kanal (bestätigt, nicht weitergereicht); ein Inhalt ohne
  JSON geht in die Dead-Letter-Queue. Das Log nennt keine Inhalte von Events.
- **Keine Obergrenze je Sitzung:** Eine Sitzung kann beliebig viele Live-Kanäle offen halten (private App). Ein
  Projekt, das eine Grenze braucht, setzt sie im Gateway oder im Proxy davor.
- **Eine Instanz:** Der Service läuft in einer Instanz. Mehrere teilen sich die Zustellungen der Queue (jede Meldung an
  genau eine), jeder Browser bekäme nur einen Teil der Meldungen.
- **Vertrag:** den Weg mit der Antwortart `text/event-stream` beschreiben; `contracttest.API.CheckEventStream` prüft
  Status und Antwortart einer Antwort.

### Startpasswort
Ein Passwort, das die Person nicht selbst gewählt hat, muss sie ändern: der erste Admin, ein von einem Admin angelegtes Konto, ein von
einem Admin zurückgesetztes Passwort. Das gilt immer, eine Einstellung dafür gibt es nicht.

- **Kennzeichen:** `must_change_password` steht in den Antworten von Login, Erneuern, `/auth/me` und `/auth/password`, auch in dem, was
  das Gateway dem Browser gibt. Im Token steht der Claim nur, solange der Zwang gilt; `tokencheck.Identity.MustChangePassword` nennt ihn.
- **Gateway:** Bis zum Ändern antwortet es auf jedem Weg mit Anmeldung mit 403 `{"error": "password_change_required"}`, vor den
  Weg-Rollen und ohne den Service zu erreichen. Frei sind `/auth/me`, `/auth/password`, `/auth/refresh` und `/auth/logout` des
  Auth-Service. Ein Service prüft das Kennzeichen nicht selbst.
- **Ende der Sperre:** Jedes Erneuern liest das Kennzeichen aus der Datenbank. Nach dem Ändern ruft das Frontend darum
  `POST /auth/refresh` auf, sonst bleibt es bis zum Ablauf des Tokens gesperrt.
- **Trotz Änderung gesperrt:** Erneuert das Gateway im selben Moment ein abgelaufenes Token, kann der Browser noch ein gesperrtes
  behalten. Bei 403 `password_change_required` ruft das Frontend darum zuerst `POST /auth/refresh` auf und zeigt die Seite nur, wenn
  `must_change_password` dann noch wahr ist.
- **Grenze:** Löscht oder sperrt ein Admin ein Konto oder setzt er das Passwort zurück, lehnt der Auth-Service die Person sofort ab: Benutzerverwaltung,
  Ändern des Passworts und `/auth/me` prüfen Sitzung und Konto in der Datenbank (401, ohne Datenbank 503). Eine geänderte Rolle gilt sofort nur
  für die Wege dort. Name, Rolle und Kennzeichen in der Antwort von `/auth/me` stammen aus dem Token, bis es erneuert ist. An anderen Services gilt ein schon
  ausgestelltes Token noch bis zu seinem Ablauf (`AUTH_TOKEN_TTL`).
- **Ablehnung:** Ein neues Passwort, das dem bisherigen gleicht, ist 422 `{"error": "invalid_user", "reason": "equals_current"}`.

### Konto löschen (`DELETE /auth/users/{id}`)
Ein Admin löscht ein Konto sofort und endgültig, samt Sitzungen; der Name ist danach wieder frei. Der letzte aktive Admin bleibt: 409 `last_admin`.

- **Meldung:** Andere Services erfahren es über `auth.user_deleted.v1` mit ID und Zeitpunkt, gespeichert in derselben Transaktion. Wer Daten zu der Person
  hält, löscht sie dann. Ist RabbitMQ nicht erreichbar, folgt die Meldung später.
- **Wartende Events:** `auth.user_changed.v1` über die Person, die noch nicht gesendet sind, entfallen. Hat sie als Admin andere wartende Events ausgelöst, gehen
  diese ohne ihren Benutzer hinaus. Wird gerade eines gesendet, wartet das Löschen darauf, höchstens 3 Sekunden: Danach
  antwortet es mit 503, und das Konto bleibt; solange RabbitMQ hängt, kann sich das wiederholen. Gesendet wird nach der Meldung keine Änderung mehr.
- **Empfänger:** Jedes Event hat dort seine eigene Queue. Eine Änderung, die nach einem Fehler wiederholt wird, kann darum nach der Meldung ankommen.
  Wer aus `auth.user_changed.v1` Daten anlegt, merkt sich die IDs gelöschter Personen und übergeht spätere Änderungen zu ihnen.
- **Kein Hook:** `auth.Options.OnUserChange` wird beim Löschen nicht aufgerufen. Eigene Tabellen eines Projekts mit Daten zum Konto brauchen einen
  Fremdschlüssel auf `users` mit `ON DELETE CASCADE`. Ohne `CASCADE` scheitert das Löschen (503), ohne Fremdschlüssel bleiben die Daten liegen.
- **Einrichten:** den Weg in die Routentabelle des Gateways eintragen und das Event in die Registry (`cmd/contracts sync`).

### Testpersonen (`auth.Options.TestUsers`, Befehle `seed` und `seed-large`)
Konten für die Entwicklung mit festen IDs und einem gemeinsamen Passwort. Das Projekt nennt sie, das Modul legt sie an.

```go
auth.Main(auth.Options{TestUsers: auth.TestUsers{
	Password: "nur-fuer-die-entwicklung",
	List: []auth.TestUser{
		{ID: "11111111-1111-4111-8111-111111111111", Name: "leiterin", Role: tokencheck.RoleAdmin},
		{ID: "22222222-2222-4222-8222-222222222222", Name: "emil", Role: tokencheck.RoleUser, Deactivated: true},
	},
	Large: auth.LargeTestSet{Count: 500, NamePrefix: "person-", Role: tokencheck.RoleUser},
}})
```

- **Vorgabe:** keine; ohne Testpersonen enden beide Befehle mit einem Fehler.
- **`seed`** stellt die Liste her: Fehlende entstehen, Geänderte bekommen Name, Rolle, Sperre und Passwort zurück. Alle anderen Konten
  bleiben, wie sie sind. **`seed-large`** stellt nur die große Menge her (`person-001` …), zusätzlich zu allem, was da ist.
- **Umgebung:** Nur wenn `DEPLOYMENT_ENVIRONMENT_NAME` `dev` oder `test` ist, und `deployment.environment.name` in
  `OTEL_RESOURCE_ATTRIBUTES` denselben Wert nennt, sonst Fehler, ohne zu schreiben. Der Container braucht die Variable selbst, dazu wie
  `migrate` `DATABASE_URL`, `OTEL_SERVICE_NAME` und `OTEL_RESOURCE_ATTRIBUTES`.
- **Alles oder nichts:** ein Lauf ist eine Transaktion. Trägt ein anderes Konto den Namen einer Testperson, endet er mit einem Fehler,
  der den Namen nennt; ebenso, wenn danach kein aktiver Admin mehr da wäre.
- **Events:** je angelegter oder in Rolle oder Sperre geänderter Testperson eines über den Postausgang, dazu der Hook. Senden tut sie der
  laufende Auth-Service, spätestens nach `RABBITMQ_RETRY_INTERVAL`, höchstens 100 je Runde. Ein wiederhergestelltes Passwort beendet
  die Sitzungen der Person, ohne Event.
- **Ein Hash für alle:** Testpersonen teilen sich den Hash des gemeinsamen Passworts, damit auch 500 in Sekunden entstehen. Konten von
  Menschen bekommen immer einen eigenen.

### Eigene Passwortregel (`auth.Options.PasswordRule`)
- **Vorgabe:** keine; es gelten nur die Passwortregeln (12–128 Zeichen, nicht gleich dem Namen).
- Die Regel gibt einen Grund (`a–z`, `_`) oder `""` zurück; sie gilt überall, wo die Passwortregeln gelten (eigenes
  Passwort, Anlegen, Zurücksetzen, erster Admin). Verletzt ein Passwort beide, gewinnt der Grund der Passwortregeln.
  Ein Grund außerhalb der Form wird als `password_rule` gemeldet. Erster Admin mit verletztem Passwort: kein Start.

### Laufzeiten (`auth.Options.Lifetimes`, `gateway.Project.Lifetimes`; Umgebung `AUTH_TOKEN_TTL`, `AUTH_IDLE_TIMEOUT`, `AUTH_SESSION_MAX_AGE`)
- **Vorgabe:** 30 Minuten, 60 Minuten, 7 Tage. Im Code gesetzt (`tokencheck.Lifetimes{TokenTTL, IdleTimeout,
  SessionMaxAge}`) gilt der Wert des Codes; ein Feld mit 0 nimmt die Umgebung, ohne sie die Vorgabe — für Gateway und
  Auth-Service gleich.
- **Gateway und Auth-Service brauchen dieselben Werte.** Das Gateway nutzt die Leerlaufzeit (Fenster zum Erneuern, Alter
  des Cookies): Steht sie nur beim Auth-Service im Code, meldet das Gateway Nutzer nach seiner eigenen Leerlaufzeit ab.
  Am einfachsten über die gemeinsamen Umgebungsvariablen (so machen es die Vorlagen); im Code denselben Wert in
  `auth.Options.Lifetimes` und `gateway.Project.Lifetimes`.
- Ein nicht positiver Wert hält Gateway bzw. Auth-Service an; die Meldung nennt die Einstellung.

### Eigene Claims (`auth.Options.Claims`)
- **Vorgabe:** keine; das Token enthält nur `sub`, `sid`, `name`, `role`, `iss`, `iat`, `exp` und, solange der Zwang gilt,
  `must_change_password` (*Startpasswort*).
- `Names` nennt die Claims, `Values(ctx, db, userID)` (`auth.DB` ist die Datenbank mit dem ORM) liefert sie bei Login und bei jedem Erneuern neu; nur genannte
  kommen ins Token. Ein Name eines festen Claims hält den Start an. Antworten des Auth-Service enthalten sie nie.
- Kann `Values` nicht liefern: Login bzw. Erneuern antwortet 503; beim Login beginnt keine Sitzung und es zählt nicht
  als Fehlversuch, beim Erneuern bleibt die Sitzung, wie sie ist.
- Services lesen einen Claim nur aus dem geprüften Token: `tokencheck.IdentityFrom(ctx)` → `Identity.Claim(name)`.

### Hook bei Benutzeränderung (`auth.Options.OnUserChange`)
- **Vorgabe:** keiner.
- Aufruf bei jeder Änderung, die ein Benutzer-Event auslöst (angelegt, Rolle, deaktiviert, reaktiviert; auch der erste
  Admin und die Testpersonen, dort einmal je Art, wenn sich Rolle und Sperre zugleich ändern), mit Benutzer-ID, Art, Rolle und Status, in der Transaktion der Änderung (`auth.DB`, mit dem ORM). Abgelehnte Änderungen
  rufen ihn nicht auf, ebenso wenig ein Aufruf ohne Änderung (Rolle ändern auf die Rolle, die der Benutzer schon hat,
  Deaktivieren eines Deaktivierten, Reaktivieren eines Aktiven: Antwort 200 mit dem Benutzer, ohne Event und Logzeile). Meldet er einen Fehler, findet die Änderung nicht statt: Antwort 500, kein Event; beim ersten
  Admin startet der Auth-Service nicht. Beim Löschen eines Kontos läuft er nicht (*Konto löschen*).

### Migrationen des Projekts (`auth.Options.Migrations`)
- **Vorgabe:** keine. Der Befehl `migrate` wendet erst die Migrationen des Moduls an (Buchhaltung `kit_migrations`), dann die des
  Projekts (Buchhaltung `project_migrations`); die Kennungen sind unabhängig. Sie liegen in `cmd/<service>/migrations`, dort findet sie die Übersicht:

```go
Migrations: []database.Migration{{ID: "0001_profile", Up: func(tx *gorm.DB) error {
	return tx.Migrator().CreateTable(&profile0001{})
}}}
```

- Scheitert eine Migration, bleibt von ihr nichts; `migrate` endet mit Exit ≠ 0 und nennt sie, die folgenden laufen nicht.
- **Datenbank einer früheren Version:** Sie muss auf dem Stand von v0.14.0 bis v0.15.1 sein. Tabellen, Spalten und Typen bleiben, `users` bekommt die
  Spalte `name_key`. Die alten Buchhaltungen `go_service_kit_migrations` und `schema_migrations` bleiben ungenutzt stehen.
- **Übersicht:** Der Befehl `schema` schreibt das Datenmodell nach allen Migrationen als JSON, ohne Datenbank:
  `go run ./cmd/auth-service schema > schema.json`, dann `overview generate service . -schema schema.json`.

## Entwicklung

`make dev-up` startet Dev-Container, Test-Datenbank und Test-Broker; `make cs-fast` ist die schnelle Prüfung,
`make quality` das Gate (`cs` → `audit` → `tests`). `make test-unit` braucht keine Datenbank (SQLite); `make tests` lässt dieselben Tests auch auf
Postgres laufen. Alle Namen, die `make` anlegt, tragen die Kennung des Clones
(`make test-namen`), zwei Clones auf einem Host stören sich nicht. Die CI läuft bei einem Versions-Tag und von Hand.
