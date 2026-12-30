# AGENTS.md

Notes for AI coding agents working on this repository.

## Project

Frisenbrief-Bot watches IMAP folders and converts the attachments of every new mail to LaTeX — optionally corrected for grammar and spelling by an LLM — then answers the mail with the originals plus the converted files.
Attachment-less mails count as body submissions when their body carries at least `--body-min-words` words (default 100, `0` off): the body itself — HTML part preferred, plain text otherwise — is converted like an attachment, and the extracted original body travels with the reply. It has a single mode: the daemon
(`internal/daemon` watches the configured folders with one persistent IMAP connection each (`internal/fetch` session: incremental UID fetch + IMAP IDLE with poll fallback), converts in memory via `process.Convert`, and answers every new mail via `internal/forward` (SMTP, same host and credentials as IMAP).
Without `--recipient` each mail is answered on the address its own recipient headers name (To first, then Cc, Resent-To, Delivered-To, X-Original-To — `fetch.Message.Recipients`, assembled in that order), so a bot on a group inbox answers exactly the group inbox the sender used; `--recipient` forces one fixed target.
`--sent-to` is an optional recipient filter, empty by default (every mail is processed).
Progress lives in `internal/state` (per-folder UIDVALIDITY + last-seen UID, JSON, atomic save). A bare invocation runs the daemon too: `cli.Split` (dispatched in `cmd/frisenbrief-bot/main.go`) treats missing first argument and flags as the daemon call.

## Commands

- Run: `go run ./cmd/frisenbrief-bot` (bare invocation is the daemon) or `go run ./cmd/frisenbrief-bot daemon --host … --email …`. The daemon takes host, email and password from `IMAP_HOST`, `IMAP_EMAIL` and `IMAP_PASSWORD` when the flags are unset (flags win) — that is how the shipped `frisenbrief-bot.service` is configured.
  It never prompts: a service must start without a terminal, missing values are an error.
- Verify like CI does (`.github/workflows/go.yml`): `go test -race -v ./...`, `go build -v ./...`, then `go vet ./...` and `gofmt -l .` (must print nothing). Run all four before pushing.
- Nix: `nix flake check` builds the package, the converter probe and the NixOS module eval check; `nix build .#frisenbrief-bot` builds the binary; `nix fmt` (nixpkgs-fmt, matching super-linter v5) formats the .nix files. Run `nix flake check` whenever `nix/` or `nixos/` changes.
- Tests are offline unit tests; no IMAP server or credentials needed.

## Commit messages

Commit messages follow the [Conventional Commits 1.0.0](https://www.conventionalcommits.org/en/v1.0.0/) specification: `<type>(<scope>): <description>`, with the description in English and in the imperative mood.
Types: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`; scopes name the affected area (`daemon`, `fetch`, `convert`, `forward`, `cli`, `process`, `nix`, `docker`, …).
Breaking changes get `!` before the colon or a `BREAKING CHANGE:` footer (`feat!:` / `fix!:`) — the release versioning is manual (tag push), but the notation documents the break. Details and examples: `CONTRIBUTING.md`.

## Gotchas

- The converter needs external tools at runtime: `pandoc`, `antiword`, `pdftotext` (poppler-utils). All three are installed in the Dockerfile's runtime stage (debian:bookworm-slim). `internal/process/process_test.go` builds a real `.docx` with pandoc and skips silently when pandoc is missing — a green test run without pandoc does not cover it.
- Convert routing (`internal/convert`): `.tex` passes through unchanged, `.pdf` → `pdftotext`, `.doc` → `antiword`, `.txt` → charset detection, everything else via pandoc —
  but only extensions that `pandoc --list-input-formats` reports. Common image formats are skipped before conversion via `convert.IsImage` (`internal/process`): they are never decoded, only forwarded as originals, and logged at Debug level.
- The plain-text routes (`.pdf`, `.doc`, `.txt` and the body of attachment-less mails) reflow through the pandoc Markdown reader (`markdown-raw_html`): hard-wrapped lines join into re-wrapped paragraphs, bullet glyphs (`•` & Co.) are normalized to `-` list items padded with the blank lines a Markdown list needs, and raw HTML is off so `<…>` stays literal text. The reflow is heuristic — headings stay paragraphs, scanned PDFs yield no text, a lone `_word_` still italicizes — and is pinned by the tests in `convert_test.go`; without pandoc the escape-only fallback (`convert.text`) ships the old behavior.
  Pandoc's output is already LaTeX and must NOT be run through the escaper again (there is a regression test for this).
- The optional LLM pass (`internal/llm` on the `sashabaranov/go-openai` SDK, on only when `--llm-endpoint` and `--llm-model` are set together — the CLI rejects a lone one and a scheme-less endpoint) is fail-open: an endpoint failure only warns and the un-improved text is forwarded.
  An answer that arrives as a regular `stop` but is much shorter than the document is rejected too: some reasoning endpoints end a generation early without flagging `length` (observed with Bienenelfe-1 on Hetzner — it cut a long article off mid-word; ratio > 5% missing and > 200 bytes, both constants in `internal/llm`).
  `--llm-reasoning-effort` and `--llm-max-tokens` pass through to the endpoint (`reasoning_effort`, `max_tokens`; empty/0 = server default — on reasoning models the default can be `high`, and reasoning tokens bill as output tokens). OpenAI's own reasoning models (GPT-6, o-series) reject a `max_tokens` cap client-side in the SDK — they want `max_completion_tokens` — so the cap only works on third-party OpenAI-compatible endpoints.
  `DefaultTimeout` is 10 minutes because reasoning runs vary wildly: identical requests took 21 s and over 280 s.
  The editor metadata never reaches the model: `process.Convert` emits the body only, and `forward` attaches `process.Header` after the LLM pass — the model never sees or touches it, and every converted file carries it, changed or not.
  A changed file carries a `% Processed by <model>` notice (`process.Stamp`) between header and text, and the stamp line is part of the body diff; unchanged files carry no notice.
  The unified diff in the mail body appears iff the final text differs (`aymanbagabas/go-udiff`, the importable copy of the Go language server's `x/tools/internal/diff`: `Unified` returns the empty string iff the texts are equal). Line endings are normalized before diffing, so a trailing-newline-only change is no change.
- The `--sent-to` filter is applied client-side after fetching headers (To, Cc, Bcc, Resent-To, Delivered-To, X-Original-To), deliberately not via IMAP SEARCH — server behavior varies and filter decisions must show up in the `--debug` log. Don't replace it with a server-side search. An empty `--sent-to` disables the recipient check (the daemon default: every mail is processed).
- The daemon must never answer its own mails: `forward.Render` stamps `Auto-Submitted: auto-generated` (RFC 3834) on every outgoing mail, and `daemon.skipReason` skips mails whose sender equals the bot account or that carry `Auto-Submitted` — a reply landing back in a watched folder would otherwise be answered forever.
  A mail with no usable recipient (and no `--recipient`) is skipped and counts as decided, like attachment-less mails.
- `--version` returns the sentinel `cli.ErrVersion`; `main()` treats it as success.
- Language split: everything in the code — identifiers, comments, flags, log and error messages, CLI output and the forwarded mail's body note — is English. German is reserved for user-facing documentation only: `README.md` and the `frisenbrief-bot.service` install comments.
  Test fixtures may contain German text content (they exercise the charset escaping and filename sanitizing); the umlaut map in `convert/latex.go` is code data, not a string.
- Logging is slog through charmbracelet/log (`log.NewWithOptions` implements `slog.Handler`), writing to stderr with no timestamp: the journal and the terminal stamp the lines themselves. charm's styles color the terminal and degrade to plain text on non-TTY output.
  The raw IMAP traffic with `--debug` bypasses the logger: `fetch.maskingWriter` writes to stderr directly because it feeds the IMAP client's DebugWriter.
- Subcommands: `cli.Split` treats a missing first argument and a flag as the daemon call, accepts the explicit `daemon` word, and rejects any other non-flag first argument as an error (no silent fallback). `ParseDaemon` never prompts — a service must start without a terminal; missing values are an error instead.
  It falls back to `IMAP_HOST`/`IMAP_EMAIL`/`IMAP_PASSWORD` for host, email and password (flags win) and has no `--verbose`: the daemon logs every step on Info level, `--debug` adds Debug.
- Daemon watermark policy (`internal/daemon`): a mail counts as processed only after a successful forward (`forward.Sender`); on SMTP failure the cycle stops at that mail and retries it after the next wait, so later mails are re-fetched but never double-sent. Rejected and attachment-less mails count as decided.
  The first run snapshots UIDNext-1 ("start from now") into the state file; a changed UIDVALIDITY resets the folder the same way. `runDaemon` probes state writability at startup and refuses to start otherwise.
- The README's `### Datenfluss` mermaid diagram mirrors the pipeline (fetch → daemon skip decisions → `process.Convert` routing → `forward` and the state watermark). Update it in the same commit whenever the data flow changes — a new skip reason, converter route or watermark rule belongs in the diagram too.
- The forward builds on the original mail: `From` is the bot account (SPF), `Reply-To`/`In-Reply-To`/`References` come from the original headers (`fetch.Message` carries them), and attachments are originals plus the `process.Convert` results.
  `process.Convert` is the in-memory core.
- SMTP (`internal/forward`): same host/credentials as IMAP, port 587 STARTTLS (default) or 465 implicit TLS; `New` strips an IMAP port suffix from `--host`. `Render` builds the RFC 5322 message with go-message/mail. The tests run a real local go-smtp server (with `AuthSession` PLAIN) for both TLS paths — keep that offline.
- Daemon robustness: the poll interval bounds most failure modes, but an `client.Idle()` call against a silently dead connection (no TCP RST) can block indefinitely — the connection was healthy moments before, so the window is small. If this ever bites, a bounded IDLE-acknowledgement wait is the fix.
- On NixOS dev machines, plain `go test` may fail with `fork/exec …/x.test: no such file or directory` for packages that pull in `net` (cgo dynamic linking against a stale interpreter path). Run `CGO_ENABLED=0 go test ./...` locally, or `go test -race` (works with CGO); CI on Ubuntu is unaffected and runs the race detector.

## Nix notes

- `nix/package.nix` builds with `buildGoModule`; its `vendorHash` must be updated whenever `go.mod`/`go.sum` change — `nix build .#frisenbrief-bot` fails and prints the expected hash.
  `goSum = ../go.sum` additionally tracks `go.sum` itself: a `go.sum` change rebuilds `goModules` and surfaces a clean hash mismatch instead of the confusing "inconsistent vendoring" error (nixpkgs #399532). On pull requests CI pushes the vendorHash fix automatically (`.github/workflows/nix.yml`); direct pushes to `main` still need the manual paste.
- The package version comes from the flake (`self.shortRev` / `dirtyShortRev` / `dev`) and is injected into `internal/cli.Version` via ldflags; don't hardcode versions there.
- `nixosModules.default` is a wrapper module defined in `flake.nix`: it imports `nixos/frisenbrief-bot.nix` and defaults `services.frisenbrief-bot.package` (`mkDefault`) to the flake's own package, so the Go toolchain matches the flake's pinned nixpkgs. The inner module has no package default on purpose; vendoring only the module file requires setting `package` explicitly.
- The module's `path` carries the three converters (`pandoc`, `antiword`, `poppler-utils`); the `converters` flake check runs all of them from exactly that PATH, so a broken converter wrapper fails the check instead of production.
- Flag spellings are coupled in three places: the daemon code (`internal/cli`), the module's `execFlags` (`nixos/frisenbrief-bot.nix`) and the eval check's greps (`flake.nix`). Renaming a flag means updating all three in one commit — the eval check fails loudly if they drift apart.
- Current nixpkgs unstable renamed `poppler_utils` to `"poppler-utils"` (quoted attribute access needed inside `with`-scopes — a bare quoted string is not a package reference).
- super-linter v5 lints changed `.nix` files with nixpkgs-fmt; the flake `formatter` is nixpkgs-fmt for the same reason. `nixpkgs-fmt` writes in place without flags (`-w` is not a valid flag).

## CI notes

- super-linter (`.github/workflows/linter.yml`) runs with `VALIDATE_GO=false`; Go is checked by `go vet` and `gofmt` in go.yml instead. Don't re-enable Go there.
- super-linter also runs textlint with a terminology rule that wants "email" instead of "E-Mail" — wrong for the German docs. The config in `.github/linters/.textlintrc` (super-linter's config directory) excludes exactly that default term while keeping the rest of the rule active; textlint fails on a config with no active rules at all.
- markdownlint's MD013 line limit is 400 with code blocks exempt, which the README's flag-help blocks rely on. super-linter lints whole changed files, not just the diff: a one-line edit to AGENTS.md surfaces pre-existing violations elsewhere in it — keep every Markdown line under the limit.
  jscpd and checkov scan the whole codebase in super-linter v7 (v5 only saw changed files), so pre-existing issues surface on every PR — keep both clean repo-wide. jscpd stays at a 0% duplicate threshold: extract shared helpers instead of ignoring duplicates.
  checkov findings are suppressed inline with `# checkov:skip=<ID>:<reason>` where the check does not apply — e.g. no HEALTHCHECK, because the bot is PID 1 and no probe can observe IMAP IDLE health.
- CodeQL was removed deliberately: it never surfaced a Go finding since the Go rewrite (its only alerts were stale `py/*` findings on the deleted `FrisenbriefBot.py`), and nobody reviews the Security tab — don't re-add it without asking.
- The Docker image publishes to `ghcr.io/avfrisia/frisenbrief-bot` on every push to `main` and is cosign-signed; `pull_request` builds don't push.
- NixOS is CI-gated (`.github/workflows/nix.yml`): every push to `main` and pull request runs `nix flake check` (package build, converter probe, module eval). It is also the guard against a stale `vendorHash` after `go.mod`/`go.sum` changes.
  Dependabot tracks Go modules (`gomod`, daily, grouped into one batch PR so each batch costs a single `vendorHash` fix) and `flake.lock` (`nix`, weekly Monday PRs; refs pinned in `flake.nix` itself are not updatable by Dependabot).
  When `nix flake check` fails on a PR with a hash mismatch, the fix step runs `determinate-nixd fix hashes --auto-apply` and pushes the corrected hash to the PR branch (`[dependabot skip] Automatically fix Nix hashes`) — verified end-to-end in PR #103.
  GitHub holds the runs triggered by that GITHUB_TOKEN push for approval (`action_required`): approve them on the PR page and they pass — still far less than computing the hash by hand. A PAT or App token for the push would remove the click. Direct pushes to `main` keep the manual paste; fork PRs are skipped (read-only token).
  That fix step is also why the workflow installs Determinate Nix (`determinate-nix-action`, a thin wrapper around `nix-installer-action` with `determinate: true`): only that daemon ships `determinate-nixd`.
  `dependabot-auto-merge.yml` re-runs `nix flake check` on nix and gomod PRs before enabling auto-merge: patch/minor updates merge automatically, majors stay open for review, and a failing check blocks the merge until fixed — with the fix step, a stale `vendorHash` self-heals instead of waiting for a human.
- The CLI version (`internal/cli/cli.go`) defaults to `dev`; GoReleaser and the Docker build (`ARG VERSION`) inject the real one via `-ldflags "-X github.com/AVFrisia/frisenbrief-bot/internal/cli.Version=…"`, so don't hardcode versions there.
- Releases run GoReleaser (config in `.goreleaser.yaml`, invoked by `release.yml` on a `v*` tag push): it builds Linux/macOS/Windows archives (amd64+arm64, `macos` naming, .zip for Windows) plus `checksums.txt` and creates the GitHub release with the generated changelog.
  A manual `workflow_dispatch` run only does `release --snapshot` and uploads the archives as workflow artifacts. Validate config changes with `goreleaser check`; a full local dry-run works with a local tag and `GITHUB_TOKEN=fake goreleaser release --clean --skip=validate` (fails only at the GitHub POST).
