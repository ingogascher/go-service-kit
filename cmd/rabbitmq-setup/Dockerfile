# Aufbau von RabbitMQ aus der Registry der Events (rabbitmq-setup, einmal beim Start des Stacks). Build-Kontext: das
# Modul-Repo in der Version, die das Projekt festlegt. Stufen: build (das Binary) → runtime (Debian slim, nur das Binary, nicht als
# root). Images mit Digest — dieselben wie in den Go-Vorlagen.
FROM golang:1.27.5-trixie@sha256:523e75d7317f946a01ec5c2be132f9b54a7440a23c82cc1c05410652921e8001 AS build
RUN DEBIAN_FRONTEND=noninteractive apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get upgrade -y \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/rabbitmq-setup ./cmd/rabbitmq-setup

FROM debian:trixie-20261123-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS runtime
RUN DEBIAN_FRONTEND=noninteractive apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get upgrade -y \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/rabbitmq-setup /usr/local/bin/rabbitmq-setup
USER 65534:65534
ENTRYPOINT ["/usr/local/bin/rabbitmq-setup"]
