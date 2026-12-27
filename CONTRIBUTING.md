# Contributing to Frisenbrief-Bot

Thank you for considering a contribution! This file explains how to build and test the bot, and how commit messages are expected to look.

## Building and testing

A Go toolchain (≥ 1.26) is enough to build and test. The converters (`pandoc`, `antiword`, `pdftotext` (poppler-utils) and `latexindent` (texlive-extra-utils)) are only needed at runtime, plus by one test that skips silently when `pandoc` is missing.

```console
[johannes@kirby frisenbrief-bot]$ go build ./cmd/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ go test -race ./...
[johannes@kirby frisenbrief-bot]$ go vet ./...
[johannes@kirby frisenbrief-bot]$ gofmt -l .
```

CI (`.github/workflows/go.yml`) runs exactly these checks — a clean `gofmt -l .` prints nothing — on every pull request; `.github/workflows/nix.yml` additionally runs `nix flake check` (package, NixOS module and converter probe) on every push and pull request. Tests are offline unit tests; no IMAP server or credentials are needed.

## Commit messages

This repository follows the [Conventional Commits 1.0.0](https://www.conventionalcommits.org/en/v1.0.0/) specification. Every commit message is structured as:

```text
<type>[optional scope][!]: <description>

[optional body]

[optional footer(s)]
```

- The **type** is one of: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`.
- The **scope**, when present, names the affected area in lower case — for example `daemon`, `fetch`, `convert`, `forward`, `cli`, `process`, `nix`, `docker` or `ci`.
- The **description** is written in English, in the imperative mood ("add", not "added" or "adds"), without a trailing period. Use the body to explain _why_ a change is made when that is not obvious from the description.
- **Breaking changes** are marked either with `!` before the colon (`feat!:`) or with a `BREAKING CHANGE:` footer describing what breaks and what to do about it. A breaking change signals a major version bump, `feat` a minor bump and `fix` a patch bump.

Examples:

```text
feat(daemon): add --name for the display name of the outgoing mails
fix(fetch): mask the LOGIN command across split writes
docs: describe the state volume for the Docker daemon
refactor(process)!: remove the disk-writing pipeline of the one-off run
chore(deps): bump sigstore/cosign-installer to v4.1.4
```

One commit per logical change is preferred; a pull request may bundle several commits if they belong together.

## For AI coding agents

`AGENTS.md` at the repository root holds the project map for agents: the package layout, the verification commands, and the gotchas that have bitten before — read it before changing anything.
