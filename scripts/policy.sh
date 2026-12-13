#!/bin/sh
# Eigene statische Regeln des Modul-Repos (Gate-Schritt `policy`). Läuft im Dev-Container.
#
# Keine Werte eines Projekts im Modul: kein Platzhalter des Template (<projekt>, <service>, <owner>,
# <schemas-submodule>, <api-port>), kein Weg des Beispiel-Service (/beispiel/…) und kein Name eines Beispiel-Dienstes
# des Template. Die Bausteine des Moduls selbst (auth-service, gateway, rabbitmq-setup) sind erlaubt.
set -u
befunde=$(grep -rnIE -e '<(projekt|service|owner|schemas-submodule|api-port)>' -e '/beispiel(/|\b)' -e 'beispiel-service' \
    --exclude-dir=.git --exclude-dir=.cover --exclude=policy.sh . | sed 's|^\./||')
if [ -n "$befunde" ]; then
    echo "$befunde"
    echo "policy: Werte eines Projekts gehören nicht ins Modul (Platzhalter des Template, Wege und Namen des Beispiel-Service)" >&2
    exit 1
fi
echo "policy: ok"
