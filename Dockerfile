# --- Build stage: compile a static binary -----------------------------------
FROM golang:1.26-bookworm AS build

# VERSION is the version reported by --version (v-prefixed tag or dev).
ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X github.com/AVFrisia/frisenbrief-bot/internal/cli.Version=${VERSION#v}" \
    -o /out/frisenbrief-bot ./cmd/frisenbrief-bot

# --- Runtime stage: converters and formatters, no Go toolchain --------------
FROM debian:bookworm-slim

ARG DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    pandoc \
    antiword \
    poppler-utils \
    texlive-extra-utils \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /usr/src/app

COPY --from=build /out/frisenbrief-bot /usr/local/bin/frisenbrief-bot

ENTRYPOINT [ "frisenbrief-bot" ]
