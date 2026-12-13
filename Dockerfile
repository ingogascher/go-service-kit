# Dev-Container des Modul-Repos (Makefile `dev-up`): gepinnte Go-Toolchain und die Werkzeuge des Gates; die Quellen
# kommen per Bind-Mount. Das Modul ist eine Bibliothek — ein ausgeliefertes Image hat nur `rabbitmq-setup`
# (cmd/rabbitmq-setup/Dockerfile). Images mit Digest; Werkzeuge mit Prüfsumme; dieselben Versionen wie in den
# Go-Vorlagen von my-claude-template.

# Debian-Basis nennt `trixie` im Tag; Prüfung: Gate-Schritt `systempakete`.
FROM golang:1.27.5-trixie@sha256:523e75d7317f946a01ec5c2be132f9b54a7440a23c82cc1c05410652921e8001 AS dev
RUN DEBIAN_FRONTEND=noninteractive apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get upgrade -y \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends shellcheck \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
ARG GOLANGCI_LINT_VERSION=2.16.0
ARG GOLANGCI_LINT_SHA256=9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758
ARG GITLEAKS_VERSION=8.30.1
ARG GITLEAKS_SHA256=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
ARG GOVULNCHECK_VERSION=v1.11.0
RUN curl -fsSL -o /tmp/golangci-lint.tar.gz \
        "https://github.com/golangci/golangci-lint/releases/download/v${GOLANGCI_LINT_VERSION}/golangci-lint-${GOLANGCI_LINT_VERSION}-linux-amd64.tar.gz" \
    && echo "${GOLANGCI_LINT_SHA256}  /tmp/golangci-lint.tar.gz" | sha256sum -c - \
    && tar -xzf /tmp/golangci-lint.tar.gz -C /usr/local/bin --strip-components=1 "golangci-lint-${GOLANGCI_LINT_VERSION}-linux-amd64/golangci-lint" \
    && curl -fsSL -o /tmp/gitleaks.tar.gz \
        "https://github.com/gitleaks/gitleaks/releases/download/v${GITLEAKS_VERSION}/gitleaks_${GITLEAKS_VERSION}_linux_x64.tar.gz" \
    && echo "${GITLEAKS_SHA256}  /tmp/gitleaks.tar.gz" | sha256sum -c - \
    && tar -xzf /tmp/gitleaks.tar.gz -C /usr/local/bin gitleaks \
    && rm /tmp/golangci-lint.tar.gz /tmp/gitleaks.tar.gz \
    && GOBIN=/usr/local/bin go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}" \
    && rm -rf /root/.cache
COPY go.mod go.sum ./
RUN go mod download && mkdir -p /go/pkg/sumdb && chmod -R a+rwX /go/pkg   # go list -m -u (outdated) schreibt in Modul-Cache und sumdb
# -buildvcs=false: das .git eines Submoduls liegt außerhalb des Mounts
ENV GOFLAGS="-mod=readonly -buildvcs=false"
# Der Dev-Container läuft als Benutzer des Hosts (docker-compose.dev.yml); ohne Angabe nie als root.
USER 65534:65534
