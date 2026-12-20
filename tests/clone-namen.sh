#!/usr/bin/env bash
# TC-001 (Vorhaben 044): Namen je Clone. Ohne Container: liest die Namen aus Makefile und docker-compose.dev.yml
# zweier Kopien des Kits in verschiedenen Verzeichnissen.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fehler=0

fail() { echo "FEHLER: $*" >&2; fehler=1; }

# given: zwei Kopien des Kits in zwei Verzeichnissen A und B
for k in a b; do
    mkdir "$work/$k"
    cp "$repo/Makefile" "$repo/docker-compose.dev.yml" "$work/$k/"
done
dir_a="$(cd "$work/a" && pwd -P)"
dir_b="$(cd "$work/b" && pwd -P)"
kennung() { printf %s "$1" | sha256sum | cut -c1-8; }

# Namen des Makefiles: Image, Dev-Container, Test-DB, Test-Broker, Builder
namen() {
    local dir="$1"
    shift
    # shellcheck disable=SC2016  # make soll $(…) auswerten, nicht die Shell
    (cd "$dir" && make -s --no-print-directory "$@" \
        --eval 'namen: ; @echo $(DEV_IMAGE) $(DEV_CONTAINER) $(TEST_DB) $(TEST_BROKER) $(BUILDER)' namen)
}

# Compose-Sicht: Projekt, Container, Image, Netz und Testdienst-Adressen, wie sie das Makefile exportiert
compose() {
    local dir="$1" image="$2" dev="$3" db="$4" broker="$5"
    (cd "$dir" && DEV_UID=1000 DEV_GID=1000 DEV_GIT_DIR="$dir" \
        DEV_IMAGE="$image" DEV_CONTAINER="$dev" TEST_DB="$db" TEST_BROKER="$broker" \
        docker compose -f docker-compose.dev.yml config)
}

# when: die Namen werden aus den Kopien gelesen
read -r -a namen_a <<<"$(namen "$dir_a")"
read -r -a namen_b <<<"$(namen "$dir_b")"
kennung_a="$(kennung "$dir_a")"
kennung_b="$(kennung "$dir_b")"

# then: A und B — jeder Name beginnt mit go-service-kit- und enthält die Kennung seines Verzeichnisses, keiner gemeinsam
[ "${#namen_a[@]}" -eq 5 ] || fail "A: fünf Namen erwartet, gelesen: ${namen_a[*]}"
[ "$kennung_a" != "$kennung_b" ] || fail "Kennungen von A und B gleich"
for n in "${namen_a[@]}"; do
    case "$n" in
        *"$kennung_a"*) ;;
        *) fail "A: '$n' ohne Kennung $kennung_a" ;;
    esac
    case "$n" in
        go-service-kit-* | bau-go-service-kit-*) ;;
        *) fail "A: '$n' beginnt nicht mit dem Namen des Kits" ;;
    esac
done
for n in "${namen_b[@]}"; do
    case "$n" in
        *"$kennung_b"*) ;;
        *) fail "B: '$n' ohne Kennung $kennung_b" ;;
    esac
    for a in "${namen_a[@]}"; do
        [ "$n" != "$a" ] || fail "Name '$n' in A und B gemeinsam"
    done
done

# then: erneuter Aufruf in A liefert dieselben Namen
[ "$(namen "$dir_a")" = "${namen_a[*]}" ] || fail "A: Namen beim zweiten Aufruf anders"

# then: Werte von der Befehlszeile bleiben unverändert (Wächter)
read -r -a namen_x <<<"$(namen "$dir_a" DEV_CONTAINER=x BUILDER=y)"
[ "${namen_x[1]}" = "x" ] || fail "DEV_CONTAINER=x überschrieben: ${namen_x[1]}"
[ "${namen_x[4]}" = "y" ] || fail "BUILDER=y überschrieben: ${namen_x[4]}"

# then: docker compose config nennt Projekt, Container, Image und Adressen der Testdienste gleich den Makefile-Namen
cfg="$(compose "$dir_a" "${namen_a[0]}" "${namen_a[1]}" "${namen_a[2]}" "${namen_a[3]}")"
erwartet=(
    "name: ${namen_a[1]}"
    "image: ${namen_a[0]}"
    "container_name: ${namen_a[1]}"
    "container_name: ${namen_a[2]}"
    "container_name: ${namen_a[3]}"
    "TEST_DATABASE_URL: postgresql://test:test@${namen_a[2]}:5432/test"
    "TEST_RABBITMQ_URL: amqp://${namen_a[3]}:5672/"
    "TEST_RABBITMQ_MANAGEMENT_URL: http://${namen_a[3]}:15672"
)
for z in "${erwartet[@]}"; do
    grep -qxF -- "$z" <<<"$(sed 's/^ *//' <<<"$cfg")" || fail "compose config ohne Zeile '$z'"
done
if grep -q "go-service-kit-dev\|go-service-kit-test\|go-service-kit-build" <<<"$cfg"; then
    fail "compose config nennt einen festen Namen"
fi

if [ "$fehler" -eq 0 ]; then echo "clone-namen: ok"; fi
exit "$fehler"
