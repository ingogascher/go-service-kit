#!/bin/sh
# Die Gate-Schritte des Modul-Repos, im Dev-Container (Makefile: `scripts/gate.sh <schritt>`, Arbeitsverzeichnis /app).
#
#   GATE_CI=1        outdated warnt nur
#   COVERAGE_MIN=70  Untergrenze der Abdeckung (Prozent)
#
# outdated meldet eine direkte Abhängigkeit, wenn es eine neuere stabile Version gibt, die laut Modul-Proxy mindestens
# sieben Tage alt ist, und nennt die neueste solche — dieselbe Regel wie im Gate der Go-Services des Template.
set -u
step=${1:?Schritt fehlt}
COVERAGE_MIN=${COVERAGE_MIN:-70}
ROOT=$(pwd)
COVER="$ROOT/.cover"

# Tests mit einer Datenbank laufen auf SQLite, wenn TEST_DATABASE_URL fehlt (Paket database/databasetest), sonst auf
# Postgres: test-unit ohne, test-integration und test-contract mit. Die Tests, die Datenbank und Broker brauchen
# (Build-Tag integration), laufen in test-integration auf beiden.
BROKER="./auth/tests/integration/... ./messaging/integration/..."
INTEGRATION="$BROKER ./live/integration/... ./database/... ./messaging"
CONTRACT="./auth/tests/contract/..."

# test_run <lauf> <go-test-argumente…> — ein Testlauf mit Abdeckung nach .cover/<lauf>/; ein roter hinterlässt
# .cover/<lauf>.rot, dann baut coverage keine Zahl.
test_run() {
    lauf=$1
    shift
    rm -rf "${COVER:?}/$lauf" && mkdir -p "$COVER/$lauf"
    if go test -count=1 -cover -coverpkg=./... "$@" -args -test.gocoverdir="$COVER/$lauf"; then
        rm -f "$COVER/$lauf.rot"
    else
        : > "$COVER/$lauf.rot"
        return 1
    fi
}

# ohne TEST_DATABASE_URL liefen die Tests still auf SQLite statt auf Postgres
postgres_noetig() {
    [ -n "${TEST_DATABASE_URL:-}" ] || { echo "$step: TEST_DATABASE_URL fehlt — die volle Prüfung braucht Postgres" >&2; exit 1; }
}

MINDESTALTER=$((7 * 24 * 3600))

# neuere_stabile <aktuell> <version …> — die stabilen Versionen über <aktuell>, die neueste zuerst.
neuere_stabile() {
    printf '%s\n' "$@" | awk 'function kern(v,  k) { sub(/^v/, "", v); sub(/\+.*/, "", v); vorab = v ~ /-/; sub(/-.*/, "", v)
            split(v, k, "."); return sprintf("%09d%09d%09d", k[1], k[2], k[3]) }
        NR == 1 { aktuell = kern($0); aktuell_vorab = vorab; next }
        /-/ { next }
        { k = kern($0); if (k > aktuell || (k == aktuell && aktuell_vorab)) print k, $0 }' | sort -r | cut -d' ' -f2
}

# veraltete_abhaengigkeiten — je veralteter direkter Abhängigkeit eine Zeile `<modul> <version> -> <version>`.
veraltete_abhaengigkeiten() {
    go list -m -u -f '{{.Path}} {{.Version}} {{.Indirect}} {{with .Update}}{{.Version}}{{end}}' all |
        while read -r modul version indirekt neueste; do
            { [ -z "$neueste" ] || [ "$indirekt" != false ]; } && continue
            # shellcheck disable=SC2046  # Versionsliste ohne den Modulpfad
            for kandidat in $(neuere_stabile "$version" $(go list -m -versions "$modul" < /dev/null | cut -s -d' ' -f2-)); do
                zeit=$(go list -m -f '{{.Time.Unix}}' "$modul@$kandidat" < /dev/null) || continue
                [ $(($(date +%s) - zeit)) -ge "$MINDESTALTER" ] || continue
                echo "$modul $version -> $kandidat"
                break
            done
        done
}

case $step in
    fmt-check)
        out=$(gofmt -l .)
        [ -z "$out" ] || { echo "$out"; echo "nicht formatiert: make format" >&2; exit 1; } ;;
    lint)
        # fmt --diff zeigt die Abweichung, endet aber nicht immer mit Exit 1: jede Ausgabe ist ein Befund.
        status=0
        out=$(golangci-lint fmt --diff) || status=1
        [ -z "$out" ] || { echo "$out"; echo "nicht formatiert: make format" >&2; status=1; }
        golangci-lint run ./... || status=1
        shellcheck scripts/*.sh tests/*.sh || status=1
        exit "$status" ;;
    format)
        golangci-lint fmt ;;
    typecheck)
        go build ./... && go vet -tags integration ./... ;;
    complexity)
        golangci-lint run --enable-only gocyclo ./... ;;
    dead-code)
        golangci-lint run --enable-only unused ./... ;;
    duplication)
        golangci-lint run --enable-only dupl ./... ;;
    policy)
        scripts/policy.sh ;;
    database-policy)
        go run ./cmd/policy ;;
    systempakete)
        scripts/pruefe-systempakete.sh "$ROOT" ;;
    deps-audit)
        govulncheck ./... ;;
    secrets)
        # Arbeitsbaum und die ganze Git-Historie: das Repo ist öffentlich, auch alte Commits sind lesbar. --verbose nennt
        # je Fund Datei, Zeile und Commit (das Geheimnis selbst bleibt geschwärzt).
        status=0
        gitleaks dir . --no-banner --redact --verbose || status=1
        if [ -e /gitdir/HEAD ]; then
            GIT_DIR=/gitdir GIT_WORK_TREE="$ROOT" gitleaks git "$ROOT" --no-banner --redact --verbose || status=1
        else
            echo "secrets: keine Git-Historie im Dev-Container (/gitdir) — make dev-up" >&2
            status=1
        fi
        exit "$status" ;;
    outdated)
        veraltet=$(veraltete_abhaengigkeiten)
        [ -z "$veraltet" ] && exit 0
        echo "$veraltet"
        [ "${GATE_CI:-}" = 1 ] && { echo "Warnung: veraltet (CI)" >&2; exit 0; }
        exit 1 ;;
    test-unit)
        unset TEST_DATABASE_URL
        status=0
        # shellcheck disable=SC2046  # Paketliste
        test_run unit $(go list ./... | grep -v -e /auth/tests/ -e /messaging/integration -e /live/integration) || status=1
        # für sich: sie messen Zeiten, die unter der Last anderer Pakete schwanken
        test_run sqlite -p 1 ./auth/tests/... || status=1
        exit "$status" ;;
    test-integration)
        postgres_noetig
        # shellcheck disable=SC2086  # Paketliste
        test_run integration -p 1 -tags integration $INTEGRATION || exit 1
        unset TEST_DATABASE_URL
        # shellcheck disable=SC2086  # Paketliste
        test_run broker -p 1 -tags integration $BROKER ;;
    test-contract)
        postgres_noetig
        # shellcheck disable=SC2086  # Paketliste
        test_run contract -p 1 $CONTRACT ;;
    coverage)
        for rot in "$COVER"/*.rot; do
            [ -e "$rot" ] || continue
            echo "coverage: $(basename "$rot" .rot) war rot — keine Abdeckung" >&2
            exit 1
        done
        dirs=""
        for l in unit sqlite integration broker contract; do
            [ -d "$COVER/$l" ] && [ -n "$(ls -A "$COVER/$l")" ] && dirs="$dirs${dirs:+,}$COVER/$l"
        done
        [ -n "$dirs" ] || { echo "coverage: keine Abdeckungsdaten — erst die Tests" >&2; exit 1; }
        go tool covdata textfmt -i="$dirs" -o "$COVER/module.out" || exit 1
        gesamt=$(go tool cover -func="$COVER/module.out" | awk '/^total:/ {sub("%", "", $3); print $3}')
        echo "== coverage: $gesamt % (Untergrenze $COVERAGE_MIN %)"
        awk -v g="$gesamt" -v min="$COVERAGE_MIN" 'BEGIN { exit !(g + 0 >= min + 0) }' ;;
    *)
        echo "unbekannter Schritt: $step" >&2
        exit 2 ;;
esac
