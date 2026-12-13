#!/usr/bin/env bash
# Prüft jedes Dockerfile und jede Compose-Datei des Repos:
#
#   - nach jedem FROM aus einem fremden Image ist die erste Anweisung ein RUN, das erst die Paketlisten
#     lädt, dann alle Pakete aktualisiert und die Listen im selben RUN wieder entfernt
#     (Debian/Ubuntu: apt-get update … apt-get upgrade … rm -rf /var/lib/apt/lists/*;
#      Alpine: apk update … apk upgrade … rm -rf /var/cache/apk/*);
#   - eine Stufe auf Debian-Basis nennt Debian 13 im Tag (`trixie`);
#   - kein eigener Prozess als root: die letzte Stufe eines Dockerfiles (das ausgelieferte Image) setzt einen
#     Benutzer, und ihr letzter `USER` ist nicht root, `0` oder `0:<gruppe>`; kein Dienst einer Compose-Datei setzt
#     `user` auf root, `0` oder `0:<gruppe>` (eine andere UID mit beliebiger Gruppe ist in Ordnung).
#
# Ein FROM einer Stufe derselben Datei (`FROM base AS runtime`) erbt die Pakete und braucht keinen
# Schritt; `FROM scratch` hat keinen Paketmanager. Als Dockerfile gilt `Dockerfile`, `*.Dockerfile` und
# `Dockerfile.*`, als Compose-Datei `docker-compose*.yml`, `compose*.yml` und `*.compose.yml` (auch `.yaml`) — überall
# im Projekt außer in node_modules/, vendor/ und .git/ (das Bau-Verzeichnis des Deploys liegt neben dem Repo).
#
# Ausnahme von der root-Regel, nur mit Grund: ein Kommentar `# root-ausnahme: <Grund>` in der letzten Stufe des
# Dockerfiles bzw. in der Zeile `user:` oder im Block des Dienstes — für ein Image, das selbst als root startet und
# die Rechte danach abgibt, oder einen Dienst, der ohne root nicht lesen kann, was er braucht.
#
# Aufruf:  scripts/pruefe-systempakete.sh [root]     (Standard: das Modul-Repo)
#
# Kopie aus my-claude-template (web-microservices/scripts/pruefe-systempakete.sh, Stand nach Vorhaben 011); eine
# Regeländerung dort wird hier von Hand nachgezogen (CHANGELOG des Template nennt sie).
# Ausgabe: je Fund eine Zeile `<datei>:<zeile>: <was fehlt>`; Exit 1 bei Funden, sonst 0.
set -uo pipefail

ROOT=${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}

# Images, die apt-get haben, aber Ubuntu sind: für sie gilt die trixie-Regel nicht — je Projekt ergänzen.
UBUNTU_IMAGES='(^|/)(eclipse-temurin|ubuntu)(:|$)'

# projektdateien <find-Ausdruck…> — die Dateien des Projekts, die auf den Ausdruck passen, relativ zur Wurzel.
projektdateien() {
    (cd "$ROOT" && find . \( -name node_modules -o -name vendor -o -name .git \) -prune -o -type f \( "$@" \) -print) \
        | sed 's|^\./||' | sort
}

dockerfiles() {
    projektdateien -name Dockerfile -o -name '*.Dockerfile' -o -name 'Dockerfile.*'
}

composedateien() {
    projektdateien -name 'docker-compose*.yml' -o -name 'docker-compose*.yaml' -o -name 'compose*.yml' \
        -o -name 'compose*.yaml' -o -name '*.compose.yml' -o -name '*.compose.yaml'
}

# One line per instruction: "<line>\t<KEYWORD>\t<arguments>", continuation lines joined, comments and
# blank lines dropped (as Docker reads the file).
instructions() { # instructions <file>
    awk '
        function flush() { if (text != "") print start "\t" text; text = "" }
        {
            line = $0
            if (text == "") {
                if (line ~ /^[ \t]*(#|$)/) next
                start = NR
            } else if (line ~ /^[ \t]*(#|$)/) next   # Docker skips comments and blank lines inside a continuation
            continued = (line ~ /\\[ \t]*$/)
            sub(/\\[ \t]*$/, "", line)
            text = text " " line
            if (!continued) flush()
        }
        END { flush() }
    ' "$1" | awk -F'\t' '{
        args = $2; sub(/^[ \t]+/, "", args)
        keyword = toupper(args); sub(/[ \t].*/, "", keyword)
        sub(/^[^ \t]+[ \t]*/, "", args)
        print $1 "\t" keyword "\t" args
    }'
}

# Whether <run> loads the lists, then upgrades, then removes the lists — all in this one RUN.
updates_debian() {
    [[ $1 =~ apt-get[[:space:]]+update.*apt-get[[:space:]]+(-[^[:space:]]+[[:space:]]+)*upgrade.*rm[[:space:]]+-[rf]+[[:space:]]+/var/lib/apt/lists ]]
}

updates_alpine() {
    [[ $1 =~ apk[[:space:]]+update.*apk[[:space:]]+upgrade.*rm[[:space:]]+-[rf]+[[:space:]]+/var/cache/apk ]]
}

# The image and alias of a FROM's arguments (options like --platform skipped), as "<image> <alias>".
stage_of() { # stage_of <from arguments>
    local word image="" alias="" expect_alias=0
    for word in $1; do
        if [ -z "$image" ]; then
            [[ $word == --* ]] && continue
            image=$word
        elif [ "${word,,}" = as ]; then
            expect_alias=1
        elif [ "$expect_alias" -eq 1 ]; then
            alias=$word
            break
        fi
    done
    echo "$image ${alias,,}"
}

check_file() { # check_file <relative path>; prints findings
    local file=$1 line keyword args stage image alias pending="" pending_image="" aliases=" "
    while IFS=$'\t' read -r line keyword args; do
        if [ -n "$pending" ]; then
            if [ "$keyword" = RUN ] && updates_debian "$args"; then
                if [[ ! $pending_image =~ $UBUNTU_IMAGES ]] && [[ $pending_image != *trixie* ]]; then
                    echo "$file:$pending: $pending_image ist Debian ohne trixie im Tag"
                fi
            elif [ "$keyword" = RUN ] && updates_alpine "$args"; then
                :
            else
                echo "$file:$pending: nach FROM $pending_image fehlt als erste Anweisung das Aktualisieren der Systempakete (update, upgrade, Listen entfernen im selben RUN)"
            fi
            pending=""
        fi
        [ "$keyword" = FROM ] || continue
        stage=$(stage_of "$args")
        image=${stage%% *}
        alias=${stage#* }
        if [ "${image,,}" != scratch ] && [[ $aliases != *" ${image,,} "* ]]; then
            pending=$line
            pending_image=$image
        fi
        [ -n "$alias" ] && aliases="$aliases$alias "
    done < <(instructions "$ROOT/$file")
    [ -z "$pending" ] || echo "$file:$pending: nach FROM $pending_image fehlt als erste Anweisung das Aktualisieren der Systempakete"
}

# ist_root <benutzer> — Exit 0, wenn der Benutzer (ohne Gruppe, ohne Anführungszeichen) root ist: `root` oder UID 0.
ist_root() {
    local benutzer=${1%%:*}
    benutzer=${benutzer//\"/}
    benutzer=${benutzer//\'/}
    [ "$benutzer" = root ] || [ "$benutzer" = 0 ]
}

# root_ausnahme_ab <datei> <zeile> — Exit 0, wenn ab dieser Zeile ein Kommentar `# root-ausnahme: <Grund>` steht.
root_ausnahme_ab() {
    awk -v ab="$2" 'NR >= ab && /^[ \t]*#[ \t]*root-ausnahme:[ \t]*[^ \t]/ { gefunden = 1; exit } END { exit !gefunden }' "$1"
}

check_user() { # check_user <relative path>; prints findings for the last stage
    local file=$1 line keyword args from_line="" user_line="" user=""
    while IFS=$'\t' read -r line keyword args; do
        case $keyword in
            FROM) from_line=$line user_line="" user="" ;;
            USER) user_line=$line user=${args%% *} ;;
        esac
    done < <(instructions "$ROOT/$file")
    [ -n "$from_line" ] || return 0
    root_ausnahme_ab "$ROOT/$file" "$from_line" && return 0
    if [ -z "$user_line" ]; then
        echo "$file:$from_line: die letzte Stufe setzt keinen Benutzer (USER) — das Image liefe als root"
    elif ist_root "$user"; then
        echo "$file:$user_line: die letzte Stufe läuft als root (USER $user)"
    fi
}

# compose_root_dienste <datei> — je Dienst, der `user` auf root setzt und nicht als Ausnahme markiert ist, eine Zeile
# "<zeile>\t<benutzer>". Ein Dienst ist ein Schlüssel eine Ebene unter `services:`. Eine Markierungszeile gehört zum Block
# der nächsten Zeile, die kein Kommentar ist: unmittelbar vor einem Dienstschlüssel zu diesem Dienst, nie zum vorherigen.
compose_root_dienste() {
    awk '
        function abschliessen() { if (zeile && !ausnahme) print zeile "\t" benutzer; zeile = ""; ausnahme = 0 }
        /^services:[ \t]*(#.*)?$/ { in_services = 1; dienst_einzug = 0; vorgemerkt = 0; next }
        /^[^ \t#]/ { if (vorgemerkt) ausnahme = 1; vorgemerkt = 0; abschliessen(); in_services = 0; next }
        !in_services { next }
        /^[ \t]*#[ \t]*root-ausnahme:[ \t]*[^ \t]/ { vorgemerkt = 1; next }
        /^[ \t]*(#.*)?$/ { next }
        {
            match($0, /^[ ]*/); einzug = RLENGTH
            if (!dienst_einzug) dienst_einzug = einzug
            if (einzug <= dienst_einzug) { abschliessen(); ausnahme = vorgemerkt; vorgemerkt = 0; next }
            if (vorgemerkt) { ausnahme = 1; vorgemerkt = 0 }
            if ($0 ~ /^[ \t]+user:/) {
                wert = $0; sub(/^[ \t]+user:[ \t]*/, "", wert)
                if (wert ~ /#[ \t]*root-ausnahme:[ \t]*[^ \t]/) ausnahme = 1
                sub(/[ \t]+#.*$/, "", wert); gsub(/["\047]/, "", wert); sub(/[ \t]+$/, "", wert)
                b = wert; sub(/:.*/, "", b)
                if (b == "root" || b == "0") { zeile = NR; benutzer = wert }
            }
        }
        END { if (vorgemerkt) ausnahme = 1; abschliessen() }
    ' "$1"
}

check_compose() { # check_compose <relative path>; prints findings
    local file=$1 line user
    while IFS=$'\t' read -r line user; do
        echo "$file:$line: der Dienst läuft als root (user: $user) — ohne Markierung root-ausnahme mit Grund"
    done < <(compose_root_dienste "$ROOT/$file")
}

findings=0
melde() { # melde <Ausgabe einer Prüfung>
    [ -n "$1" ] || return 0
    echo "$1"
    findings=$((findings + $(wc -l <<< "$1")))
}
while IFS= read -r file; do
    melde "$(check_file "$file")"
    melde "$(check_user "$file")"
done < <(dockerfiles)
while IFS= read -r file; do
    melde "$(check_compose "$file")"
done < <(composedateien)

if [ "$findings" -gt 0 ]; then
    echo "$findings Fund(e)" >&2
    exit 1
fi
