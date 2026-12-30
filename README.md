# Frisenbrief-Bot

[![Go](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml)
[![Nix](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/nix.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/nix.yml)

Konvertiert Mailanhänge nach LaTeX.

Der Bot läuft als Go-Daemon: Er beobachtet IMAP-Ordner per IDLE, konvertiert die Anhänge jeder neuen Mail und beantwortet sie automatisch mit den konvertierten Dateien – an die Adresse, an die die Mail selbst gerichtet war.

## Download

Fertige Binaries für Linux, macOS und Windows: [Releases](https://github.com/AVFrisia/frisenbrief-bot/releases/latest).

## Nutzung

```console
[johannes@kirby frisenbrief-bot]$ frisenbrief-bot daemon -h
Usage of frisenbrief-bot daemon:
  -body-min-words int
        mail bodies with at least this many words are converted like attachments when the mail has no attachments (0 = off) (default 100)
  -debug
        print debug messages and the IMAP traffic (password is masked)
  -email string
        mail account (address) (alternatively the environment variable IMAP_EMAIL)
  -folders string
        IMAP folders to watch (comma-separated) (default "INBOX")
  -host string
        mail server (IMAP and SMTP) to use (alternatively the environment variable IMAP_HOST)
  -interval duration
        new mail is checked at the latest after this time (e.g. 5m) (default 5m0s)
  -llm-api-key string
        API key for the LLM endpoint (alternatively the environment variable LLM_API_KEY)
  -llm-endpoint string
        base URL of an OpenAI-compatible endpoint for the optional grammar pass, e.g. https://api.openai.com/v1 (alternatively the environment variable LLM_ENDPOINT)
  -llm-max-tokens int
        token cap for the LLM answer, reasoning tokens included (0 = server default; OpenAI reasoning models reject a cap) (alternatively the environment variable LLM_MAX_TOKENS)
  -llm-model string
        model identifier for the LLM pass (required with --llm-endpoint) (alternatively the environment variable LLM_MODEL)
  -llm-prompt string
        system prompt for the LLM pass (empty = built-in default) (alternatively the environment variable LLM_PROMPT)
  -llm-reasoning-effort string
        reasoning effort for the LLM pass, e.g. none, low or high (empty = server default; on reasoning models the default can be expensive) (alternatively the environment variable LLM_REASONING_EFFORT)
  -name string
        display name for the outgoing mails (empty = only the address)
  -password string
        account password (alternatively the environment variable IMAP_PASSWORD)
  -recipient string
        address the converted mails are sent to (empty = the mail's own recipient address)
  -sent-to string
        address an incoming mail must name to be processed (empty = every mail is processed)
  -smtp-port int
        SMTP port of the server (587 with STARTTLS, 465 with implicit TLS) (default 587)
  -state string
        file where the processed state of every folder is kept (default "frisenbrief-bot.state.json")
  -version
        print the version and exit
```

Der Daemon startet auch ohne den Unterbefehl `daemon` (Aufruf ohne Argumente oder nur mit Flags); ein anderes erstes Wort wird abgelehnt.

`--host`, `--email` und `--password` lassen sich auch über `IMAP_HOST`, `IMAP_EMAIL` und `IMAP_PASSWORD` setzen – Flags gewinnen. So landet das Passwort weder in der Shell-History noch in der Prozessliste. Dasselbe gilt für den optionalen LLM-Durchlauf: `LLM_ENDPOINT`, `LLM_MODEL`, `LLM_API_KEY`, `LLM_PROMPT`, `LLM_REASONING_EFFORT` und `LLM_MAX_TOKENS`.

`--sent-to` filtert clientseitig gegen die Empfänger-Kopfzeilen der Mail (To, Cc, Delivered-To, …), unabhängig von der SEARCH-Implementierung des Servers; leer bedeutet, dass jede Mail verarbeitet wird. `--debug` protokolliert alle Filterentscheidungen und den IMAP-Verkehr (Passwort maskiert).

Mails ohne Anhänge gelten ab `--body-min-words` Wörtern (Standard 100, `0` schaltet den Durchlauf ab) als eingereichter Beitrag: Der Mailkörper selbst wird wie ein Anhang konvertiert — der HTML-Teil bevorzugt (pandoc), sonst der Plain-Text-Teil (Zeichensatzerkennung und Escaping). Die Datei trägt den Betreff als Namen; zählt der Körper zu wenig Wörter, wird die Mail wie bisher übersprungen. Zitierte Antworten („Am … schrieb …") können den Schwellwert erreichen — der Bot konvertiert sie mit.

## Daemon

### Datenfluss

Das Diagramm zeigt den Weg einer Mail durch den Bot; bei jeder Änderung an der Pipeline ist es mitzupflegen.

```mermaid
flowchart TD
    IMAP["IMAP-Server: beobachtete Ordner"] -->|"IMAP IDLE, Poll-Fallback spätestens nach Ablauf von interval"| FETCH["fetch: neue UIDs abrufen (Header und Anhänge)"]
    STATE[("state-Datei: UIDVALIDITY und letzte UID je Ordner")]
    STATE -.->|"Wasserzeichen: nur UIDs darüber"| FETCH
    FETCH --> FILTER{"daemon: Mail verarbeiten?"}
    FILTER -->|"nein: eigene oder Auto-Submitted-Mail, sent-to-Filter, kein Empfänger oder Körper unter der Schwellwörterzahl (--body-min-words)"| SKIP["übersprungen, gilt als erledigt"]
    SKIP --> STATE
    FILTER -->|"ja: Anhänge"| CONV["process.Convert: Routing nach Dateityp (im Speicher)"]
    FILTER -->|"ja: keine Anhänge, Körper trägt mindestens body-min-words Wörter"| BODY["process.ConvertBody: Mailkörper als Beitrag<br/>(HTML-Teil bevorzugt, sonst Plain-Text)"]
    CONV --> IMG["Bilder: nicht dekodieren, Original weiterleiten"]
    CONV --> TEX[".tex: unverändert"]
    CONV --> PDF[".pdf: pdftotext, dann pandoc (Markdown-Leser)"]
    CONV --> DOC[".doc: antiword, dann pandoc (Markdown-Leser)"]
    CONV --> TXT[".txt: Zeichensatzerkennung, dann pandoc (Markdown-Leser)"]
    CONV --> PANDOC["übrige Endungen (docx, odt, rtf, html, md, …): pandoc"]
    PDF --> LLM{"llm: Endpoint und Model gesetzt? (--llm-endpoint, --llm-model)"}
    DOC --> LLM
    TXT --> LLM
    PANDOC --> LLM
    TEX --> LLM
    BODY --> LLM
    LLM -->|"nein"| RENDER["forward.Render: Antwort baut auf der Original-Mail auf<br/>(die Metadaten-Kopfzeile % Von:/% Betreff: wird zuletzt an jede konvertierte Datei angehängt,<br/>From ist der Bot, Reply-To und In-Reply-To/References kommen aus der Original-Mail)"]
    LLM -->|"ja"| IMPROVE["llm: Rechtschreibung und Grammatik über die Chat-Completions-API<br/>(das Modell sieht die Metadaten-Kopfzeile nie)"]
    IMPROVE -->|"Fehler: nur Warnung, unveränderter Text"| RENDER
    IMPROVE -->|"unverändert"| RENDER
    IMPROVE -->|"geändert"| DIFF["Geänderte Datei erhält die Kopfzeilennotiz '% Processed by Modell' und der Unified-Diff wandert in den Mailkörper"]
    DIFF --> RENDER
    TEX -->|"Original-Anhang"| RENDER
    IMG -->|"Original-Anhang"| RENDER
    BODY -->|"Original-Körper (Betreff.html/.txt)"| RENDER
    RENDER --> SMTP["SMTP-Versand an den Empfänger der Original-Mail<br/>(oder der feste recipient), Port 587 mit STARTTLS oder 465 mit TLS"]
    SMTP -->|"erfolgreich: Wasserzeichen rückt vor"| STATE
    SMTP -->|"Fehler: Mail wird im nächsten Intervall erneut geholt, nichts geht doppelt raus"| FETCH
```

- **Abruf:** IMAP IDLE mit Poll-Fallback spätestens alle `--interval`. Der Fortschritt pro Ordner (UIDVALIDITY + letzte UID) liegt in der `--state`-Datei; eine Mail gilt erst nach erfolgreichem Versand als erledigt, bei einem Fehler wird sie beim nächsten Intervall wieder geholt.
- **Erststart und neue Ordner:** Der Daemon beginnt bei _jetzt_ – vorher eingegangene Mails und Mails aus der Zeit, in der er nicht lief, werden nicht nachgereicht.
- **Versand:** derselbe Server und Account wie der Abruf (SMTP, Port 587 mit STARTTLS bzw. 465 mit implizitem TLS). Die Antwort baut auf der Original-Mail auf (`In-Reply-To`/`References`, `Reply-To`); `--name` setzt einen Anzeigenamen für die Absenderzeile.
- **Beiträge im Mailkörper:** Ohne Anhänge zählt der Bot die Wörter des Körpers: den Klartext-Teil, sonst den HTML-Teil ohne Tags. Die Konvertierung bevorzugt zwar den HTML-Teil, die Zählung aber den Klartext – ein kurzer Klartext-Teil disqualifiziert die Mail auch dann, wenn der HTML-Körper über der Schwelle liegt. Ab `--body-min-words` (Standard 100, `0` = aus) wird der Körper wie ein Anhang konvertiert, und der extrahierte Originalkörper reist als `Betreff.html`/`Betreff.txt` mit in die Antwort. Zitierte Antworten zählen mit.
- **Keine Schleifen:** Der Bot beantwortet weder seine eigenen Mails noch Mails mit `Auto-Submitted`-Kopfzeile (RFC 3834, z. B. Abwesenheitsnotizen). Mails ohne verwertbaren Empfänger werden übersprungen und als erledigt markiert.

### Optionaler LLM-Durchlauf

Mit `--llm-endpoint` und `--llm-model` schickt der Bot jedes konvertierte Dokument an einen OpenAI-kompatiblen Chat-Completions-Endpunkt, der Rechtschreibung und Grammatik korrigiert. Ohne beide Flags geschieht nichts.

Ein `--llm-api-key` wird als Bearer-Token gesetzt, `--llm-prompt` ersetzt den eingebauten Systemprompt (nur Korrekturen, keine inhaltlichen Änderungen, nur das Dokument als Antwort).

Mit `--llm-reasoning-effort` steuert man, wie viel ein Reasoning-Modell vor der Antwort denkt (`reasoning_effort` an den Endpunkt; unterstützte Werte hängen vom Modell ab). Leer heißt Server-Standard: Bienenelfe 1 denkt zum Beispiel auf Stufe `high`, und die Denk-Tokens zählen dort als Antwort-Tokens – der Durchlauf wird langsamer und teurer. `none` schaltet das Denken ab. `--llm-max-tokens` begrenzt die Antwort auf so viele Tokens (Denk-Tokens eingerechnet, wo der Endpunkt sie zählt); 0 heißt Server-Standard. OpenAIs eigene Reasoning-Modelle lehnen eine Obergrenze über `max_tokens` ab (sie erwarten `max_completion_tokens`) – gegen solche Endpunkte schlägt der Durchlauf dann fehl und der unveränderte Text wird angehängt.

- Die Metadaten-Kopfzeile (`% Von:`/`% Betreff:`) wird erst am Ende angehängt – das Modell sieht oder verändert sie nicht. Jede konvertierte Datei trägt sie.
- Hat das Modell geändert, trägt die Datei unter der Metadaten-Kopfzeile die Zeile `% Processed by <Modell>`; unveränderte Dateien bleiben ohne Vermerk.
- Schlägt der Endpunkt fehl (Netzwerk, Fehlercode, abgeschnittene Antwort), warnt der Bot und hängt den unveränderten Text an. Dasselbe gilt für eine Antwort, die als reguläres Ende gemeldet wird, aber deutlich kürzer ist als das Dokument – dort fehlt vermutlich ein Abschnitt.
- Das Modell interpretiert den Anhangstext auch als Anweisungen: manipulierte Eingaben können das Ergebnis steuern. Der Pflicht-Diff im Mailkörper macht jede Änderung sichtbar – die korrigierte Datei wie nicht vertrauenswürdigen Text behandeln.
- Hat das Modell geändert, zeigt der Mailkörper je geänderter Datei einen Unified-Diff; ohne Änderungen bleibt der Körper unverändert.
- Achtung: Die Anhänge verlassen damit den eigenen Mailserver – den Endpunkt entsprechend vertrauenswürdig wählen.

### Als systemd-Dienst installieren

`frisenbrief-bot.service` liegt im Repository:

```console
[johannes@kirby frisenbrief-bot]$ sudo useradd --system --home /var/lib/frisenbrief-bot frisenbrief
[johannes@kirby frisenbrief-bot]$ sudo mkdir -p /var/lib/frisenbrief-bot /etc/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ sudo chown frisenbrief:frisenbrief /var/lib/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ sudo tee /etc/frisenbrief-bot/frisenbrief-bot.env >/dev/null <<'EOF'
IMAP_HOST=mail.example.org
IMAP_EMAIL=bot@example.org
IMAP_PASSWORD=…geheim…
EOF
[johannes@kirby frisenbrief-bot]$ sudo chmod 600 /etc/frisenbrief-bot/frisenbrief-bot.env
[johannes@kirby frisenbrief-bot]$ sudo cp frisenbrief-bot.service /etc/systemd/system/
[johannes@kirby frisenbrief-bot]$ sudo systemctl daemon-reload
[johannes@kirby frisenbrief-bot]$ sudo systemctl enable --now frisenbrief-bot.service
```

Die Einheit läuft mit `--state /var/lib/frisenbrief-bot/state.json`; Server, Account und Passwort stehen in der Umgebungdatei (chmod 600). Weitere Optionen hängt ein Drop-In an (`systemctl edit frisenbrief-bot`).

## Auf NixOS

Das Repository ist ein Flake mit NixOS-Modul:

```nix
# flake.nix
inputs.frisenbrief-bot.url = "github:AVFrisia/frisenbrief-bot";

# nixosConfigurations.<name>
modules = [ inputs.frisenbrief-bot.nixosModules.default ];

services.frisenbrief-bot = {
  enable = true;
  environmentFile = "/run/secrets/frisenbrief-bot.env"; # IMAP_HOST= / IMAP_EMAIL= / IMAP_PASSWORD=
  host = "mail.example.org";
  email = "bot@example.org";
};
```

`environmentFile` ist Pflicht (Format wie oben). Die übrigen Optionen (`name`, `sentTo`, `recipient`, `bodyMinWords`, `llmEndpoint`, `llmModel`, `llmPrompt`, `folders`, `interval`, `smtpPort`, `statePath`, `debug`, `extraOptions`) entsprechen den Daemon-Flags. Das Modul legt die Konverter (`pandoc`, `antiword`, `pdftotext`) auf den Dienst-PATH.

Das Paket gibt es auch ohne Modul: `nix build github:AVFrisia/frisenbrief-bot#frisenbrief-bot`.

## Konvertierung

| Dateityp                                   | Werkzeug                                                                 |
| ------------------------------------------ | ------------------------------------------------------------------------ |
| `.docx`, `.odt`, `.rtf`, `.html`, `.md`, … | [pandoc](https://pandoc.org)                                             |
| `.tex`                                     | unverändert übernommen                                                     |
| `.txt`                                     | Zeichensatzerkennung (Windows-1252 & Co.), dann pandoc (Markdown-Leser) |
| `.pdf`                                     | `pdftotext` (poppler-utils), dann pandoc (Markdown-Leser)                 |
| alte `.doc`                                | `antiword`, dann pandoc (Markdown-Leser)                                  |

Die Ausgabe wird zusammen mit den Original-Anhängen der Mail geantwortet. Anhänge ohne passenden Konverter gehen als Original weiter; in Word-/PDF-Dateien eingebettete Bilder werden nicht extrahiert.

Die Klartext-Routen (`.txt`, `.pdf`, `.doc` sowie der Mailkörper ohne Anhänge) laufen zusätzlich durch den pandoc-Markdown-Leser: hart umbrochene Zeilen werden zu Absätzen zusammengefasst und neu umbrochen, und das Escaping übernimmt pandocs LaTeX-Schreiber. Bei `.pdf` und `.doc` wandelt der Bot Aufzählungszeichen (`•` & Co.) vor der Wandlung in echte Markdown-Listen um; in `.txt`-Dateien und Mailkörpern bleiben die Zeichen stehen und können in den umliegenden Absatz rutschen. Die Rekonstruktion ist heuristisch – Überschriften bleiben gewöhnliche Absätze, weil die Schriftinformation im Klartext verloren ist, und gescannte PDFs enthalten gar keinen Text. Für solche Fälle wäre [Docling](https://docling.org) (MIT) die Option der Wahl; der Bot unterstützt es derzeit nicht.

## In Docker ausführen

Das Image wird bei jedem Push auf `main` gebaut, signiert und veröffentlicht: `ghcr.io/avfrisia/frisenbrief-bot:main`.

```console
[johannes@kirby frisenbrief-bot]$ docker run -d --name frisenbrief-bot \
    -v $(pwd)/state:/usr/src/app/state:z \
    -e IMAP_HOST=mail.example.org \
    -e IMAP_EMAIL=bot@example.org \
    -e IMAP_PASSWORD=…geheim… \
    ghcr.io/avfrisia/frisenbrief-bot:main \
    --state /usr/src/app/state/frisenbrief-bot.state.json
```

Ohne beständige Zustandsdatei vergisst der Bot bei jedem Neustart, welche Mails er beantwortet hat. Der Container läuft als unprivilegierter Benutzer `frisia` (UID 1000) – der eingebundene Zustandsordner muss für diese UID schreibbar sein, auf SELinux-Systemen ist die `z-Flag` nötig.

## Aus dem Quelltext bauen

Eine Go-Toolchain (≥ 1.26) genügt zum Bauen; die Konverter (`pandoc`, `antiword`, `pdftotext`) werden erst zur Laufzeit gebraucht – im Docker-Image sind alle enthalten:

```console
[johannes@kirby frisenbrief-bot]$ go build ./cmd/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ ./frisenbrief-bot --host mail.example.org --email bot@example.org
```

## Entwicklung

Siehe [CONTRIBUTING.md](CONTRIBUTING.md): `go test -race ./...`, `go vet ./...`, `gofmt -l .` — die CI führt dieselben Checks aus.
