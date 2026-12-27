# --- Build stage: compile a static binary -----------------------------------
FROM golang:1.27-bookworm AS build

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
# The bot runs as PID 1, so container exit already signals process death,
# and no external probe can observe IMAP IDLE health.
# checkov:skip=CKV_DOCKER_2:the bot is PID 1; liveness is container exit
FROM debian:bookworm-slim

ARG DEBIAN_FRONTEND=noninteractive
# The converter packages stay unpinned: exact versions go stale with every
# bookworm point release and would break the build.
# hadolint ignore=DL3008
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    pandoc \
    antiword \
    poppler-utils \
    texlive-extra-utils \
    && rm -rf /var/lib/apt/lists/*

# A dedicated unprivileged user runs the bot. The state folder is
# created up front and owned by that user, so a bind mount only needs
# matching permissions on the host side. Without a persistent --state
# the daemon loses its watermark on every restart.
RUN useradd --create-home --uid 1000 frisia \
    && mkdir -p /usr/src/app/state \
    && chown frisia:frisia /usr/src/app/state

WORKDIR /usr/src/app

COPY --from=build /out/frisenbrief-bot /usr/local/bin/frisenbrief-bot

USER frisia

ENTRYPOINT [ "frisenbrief-bot" ]
