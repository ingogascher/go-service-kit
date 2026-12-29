# go-service-kit — Quality Gate des Modul-Repos (Go-Modul github.com/ingogascher/go-service-kit).
#
#   quality    = cs → audit → tests   (billig vor teuer; make bricht beim ersten Fehler ab)
#   quality-ci = dasselbe Gate, wie es die CI fährt: veraltete Abhängigkeiten warnen nur
#   cs-fast    = Formatierung, eigene Regeln, Systempakete und Benutzer — ohne Kompilieren, die schnelle Prüfung
#
# Alles läuft im Dev-Container (`dev-up`, docker-compose.dev.yml), nie mit der lokalen Toolchain. Die Integrationstests
# laufen gegen die Wegwerf-Datenbank und den Wegwerf-Broker daneben.

COMPOSE       := docker compose -f docker-compose.dev.yml
# Alle Namen tragen die Kennung dieses Clones (Pfad des Verzeichnisses): zwei Clones teilen keinen Container, kein
# Image, kein Netz und keinen Builder. Werte von der Befehlszeile gehen vor.
KENNUNG       := $(shell printf %s "$(CURDIR)" | sha256sum | cut -c1-8)
PREFIX        := go-service-kit-$(KENNUNG)
DEV_IMAGE     := $(PREFIX)-build
DEV_CONTAINER := $(PREFIX)-dev
TEST_DB       := $(PREFIX)-test-db
TEST_BROKER   := $(PREFIX)-test-broker
# docker-compose.dev.yml liest die Namen aus der Umgebung
export DEV_IMAGE DEV_CONTAINER TEST_DB TEST_BROKER
DEV_EXEC      := docker exec $(DEV_CONTAINER)
COVERAGE_MIN  ?= 70

# Image-Builds nutzen nie den Docker-Build-Cache: er wird vor dem Build geleert und danach wieder — auch wenn der
# Build scheitert; es zählt dessen Exit-Code. Gebaut wird im eigenen Builder (Speicherlimit BUILDER_MEMORY), geleert
# nur dieser — nie der Standard-Builder „default“ von Docker.
BUILDER ?= $(PREFIX)-bau
BUILDER_MEMORY ?= 4g
ENSURE_BUILDER := docker buildx inspect $(BUILDER) >/dev/null 2>&1 \
	|| docker buildx create --name $(BUILDER) --driver docker-container --driver-opt memory=$(BUILDER_MEMORY) >/dev/null
BUILD := docker buildx build --builder $(BUILDER) --load --no-cache
FREE_BUILD_CACHE := docker buildx prune --builder $(BUILDER) -af >/dev/null || echo "Warnung: Build-Cache nicht geleert" >&2
# Benutzer des Hosts und Git-Verzeichnis (bei einem Submodul außerhalb des Arbeitsbaums) für docker-compose.dev.yml
DEV_ENV := DEV_UID=$$(id -u) DEV_GID=$$(id -g) DEV_GIT_DIR=$$(git rev-parse --absolute-git-dir)

# Die Schritte selbst stehen in scripts/gate.sh und laufen im Dev-Container.
GATE := $(DEV_EXEC) env GATE_CI="$(GATE_CI)" COVERAGE_MIN=$(COVERAGE_MIN) scripts/gate.sh

.PHONY: help quality quality-ci cs cs-fast audit tests lint format typecheck complexity dead-code duplication \
	policy database-policy systempakete test-namen deps-audit secrets outdated test-unit test-integration test-contract coverage \
	dev-ensure dev-up dev-down dev-shell

help: ## Diese Hilfe
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

# --- Gate ---------------------------------------------------------------------------------------

quality: cs audit tests ## Komplettes Gate — vor jedem Push und jedem Tag

quality-ci: export GATE_CI := 1
quality-ci: cs audit tests ## Dasselbe Gate, wie es die CI fährt (outdated nur Warnung)

cs-fast: dev-ensure test-namen ## Ohne Kompilieren: Formatierung, eigene Regeln, Systempakete, Benutzer der Container, Namen je Clone
	@$(GATE) fmt-check
	@$(GATE) policy
	@$(GATE) systempakete

cs: lint typecheck complexity dead-code duplication policy database-policy systempakete ## Statische Prüfung

lint: dev-ensure ## golangci-lint (inkl. Formatierung, prüfen statt umschreiben), shellcheck über die Skripte
	@$(GATE) lint

format: dev-ensure ## Formatieren (kein Gate-Schritt)
	@$(GATE) format

typecheck: dev-ensure ## Kompilieren und go vet
	@$(GATE) typecheck

complexity: dev-ensure ## Zyklomatische Komplexität (gocyclo, Grenze in .golangci.yml)
	@$(GATE) complexity

dead-code: dev-ensure ## Ungenutzter Code (unused)
	@$(GATE) dead-code

duplication: dev-ensure ## Copy-Paste-Erkennung (dupl)
	@$(GATE) duplication

policy: dev-ensure ## Eigene Regeln (scripts/policy.sh): keine Werte eines Projekts im Modul
	@$(GATE) policy

database-policy: dev-ensure ## Datenbank nur über das ORM und nur in Repositories (cmd/policy; wertet Typen aus, darum nicht in cs-fast)
	@$(GATE) database-policy

systempakete: dev-ensure ## Dockerfiles und Compose: Systempakete aktuell, Debian = trixie, kein root
	@$(GATE) systempakete

audit: deps-audit secrets outdated ## Abhängigkeiten und Geheimnisse

deps-audit: dev-ensure ## Bekannte Lücken, die der Code erreicht (govulncheck)
	@$(GATE) deps-audit

secrets: dev-ensure ## Keine Geheimnisse im Arbeitsbaum und in der Git-Historie (gitleaks)
	@$(GATE) secrets

outdated: dev-ensure ## Direkte Abhängigkeiten hinter der neuesten Version (CI: nur Warnung)
	@$(GATE) outdated

# --- tests: offline und deterministisch; die Suite läuft je Gate einmal ---------------------------

tests: test-namen test-unit test-integration test-contract coverage ## Alle Tests

test-namen: ## Namen je Clone (tests/clone-namen.sh, auf dem Host, ohne Container)
	@bash tests/clone-namen.sh

test-unit: dev-ensure ## Schnell, ohne Datenbank-Container und Broker: Tests mit Datenbank auf SQLite
	@$(GATE) test-unit

test-integration: dev-ensure ## Gegen Postgres und Wegwerf-Broker: Datenbank, Auth-Service, Migrationen, Outbox, Messaging
	@$(GATE) test-integration

test-contract: dev-ensure ## Events gegen das eingebettete Schema, Antworten des Auth-Service (Postgres)
	@$(GATE) test-contract

coverage: dev-ensure ## Abdeckungs-Untergrenze aus den Läufen oben (kein zweiter Testlauf)
	@$(GATE) coverage

# --- Dev-Container ----------------------------------------------------------------------------------

dev-ensure: ## Dev-Container starten, falls er nicht läuft
	@docker ps --filter name=^/$(DEV_CONTAINER)$$ --format '{{.Names}}' | grep -q . \
		|| $(MAKE) dev-up

dev-up: ## Dev-Container, Wegwerf-Datenbank und Wegwerf-Broker (neu) bauen und starten
	$(ENSURE_BUILDER); $(FREE_BUILD_CACHE); $(BUILD) --target dev -t $(DEV_IMAGE) .; status=$$?; \
		$(FREE_BUILD_CACHE); exit $$status
	$(DEV_ENV) $(COMPOSE) up -d --force-recreate
	@i=0; until docker exec $(TEST_DB) pg_isready -h 127.0.0.1 -U test -d test -q; do \
		i=$$((i + 1)); [ $$i -lt 60 ] || { echo "Wegwerf-Datenbank nicht bereit" >&2; exit 1; }; sleep 1; done
	@i=0; until docker exec $(TEST_BROKER) rabbitmq-diagnostics -q check_port_listener 15672 >/dev/null 2>&1; do \
		i=$$((i + 1)); [ $$i -lt 90 ] || { echo "Wegwerf-Broker nicht bereit" >&2; exit 1; }; sleep 1; done
	@echo "Dev-Container '$(DEV_CONTAINER)' läuft — weiter mit: make quality"

dev-down: ## Dev-Container, Wegwerf-Datenbank und Wegwerf-Broker entfernen
	-$(DEV_ENV) $(COMPOSE) down -v

dev-shell: dev-ensure ## Shell im Dev-Container
	docker exec -it $(DEV_CONTAINER) sh
