# AGENTS.md

Notes for AI coding agents working on this repository.

## Project

Frisenbrief-Bot fetches mails sent to the Frisenbrief address over IMAP and converts their attachments to LaTeX, sorted by sender and subject.
Pipeline: `cmd/frisenbrief-bot/main.go` → `internal/cli` (flags + interactive prompts) → `internal/fetch` (IMAP, streams over a channel) →
`internal/process` (worker pool, writes each mail's attachments + LaTeX under `output/`) → `internal/convert` → `internal/touchup` (latexindent).

This branch is the Go rewrite; `main` still holds the old Python implementation (poetry). Don't use files on `main` as a reference for the current code.

## Commands

- Run: `go run ./cmd/frisenbrief-bot`. Missing flag values (`--host`, `--email`, `--passwort`, `--datum`) are prompted interactively; the password is read without echo, so the program needs a real terminal or piped stdin.
- Verify like CI does (`.github/workflows/go.yml`): `go test -race -v ./...`, `go build -v ./...`, then `golangci-lint run --timeout=5m`. Run all three before pushing.
- Tests are offline unit tests; no IMAP server or credentials needed.

## Gotchas

- The converter needs external tools at runtime: `pandoc`, `antiword`, `pdftotext` (poppler-utils), `latexindent` (texlive-extra-utils). All four are installed in the Dockerfile's runtime stage (debian:bookworm-slim). `internal/process/process_test.go` builds a real `.docx` with pandoc and skips silently when pandoc is missing — a green test run without pandoc does not cover it.
- Convert routing (`internal/convert`): `.tex` passes through unchanged, `.pdf` → `pdftotext`, `.doc` → `antiword`, `.txt` → charset detection + LaTeX escaping, everything else via pandoc —
  but only extensions that `pandoc --list-input-formats` reports. Common image formats are skipped before conversion via `convert.IsImage` (`internal/process`): they are only archived under `original/`, never decoded, and logged at Debug level.
  Pandoc's output is already LaTeX and must NOT be run through the escaper again (there is a regression test for this).
- A missing or failing `latexindent` is only a warning, never an error (`internal/touchup`).
- The `--sent-to`/`--datum` filter is applied client-side after fetching headers (To, Cc, Bcc, Resent-To, Delivered-To, X-Original-To), deliberately not via IMAP SEARCH — server behavior varies and filter decisions must show up in the `--debug` log. Don't replace it with a server-side search.
- `--version` returns the sentinel `cli.ErrVersion`; `main()` treats it as success.
- User-facing strings (prompts, errors, usage text) are German, including Germanized flag names and the `TT-MM-JJJJ` date format (Go layout `02-01-2006`); code comments are English. Preserve that split.

## CI notes

- super-linter (`.github/workflows/linter.yml`) runs with `VALIDATE_GO=false`; Go is linted by golangci-lint in go.yml instead. Don't re-enable Go there.
- The Docker image publishes to `ghcr.io/avfrisia/frisenbrief-bot` on every push to `main` and is cosign-signed; `pull_request` builds don't push.
- The CLI version (`internal/cli/cli.go`) defaults to `dev`; GoReleaser and the Docker build (`ARG VERSION`) inject the real one via `-ldflags "-X github.com/AVFrisia/frisenbrief-bot/internal/cli.Version=…"`, so don't hardcode versions there.
- Releases run GoReleaser (config in `.goreleaser.yaml`, invoked by `release.yml` on a `v*` tag push): it builds Linux/macOS/Windows archives (amd64+arm64, `macos` naming, .zip for Windows) plus `checksums.txt` and creates the GitHub release with a German per-OS download table from `release.header`.
  A manual `workflow_dispatch` run only does `release --snapshot` and uploads the archives as workflow artifacts. Validate config changes with `goreleaser check`; a full local dry-run works with a local tag and `GITHUB_TOKEN=fake goreleaser release --clean --skip=validate` (fails only at the GitHub POST).
