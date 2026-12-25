# Frisenbrief-Bot

[![Lint Code Base](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/linter.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/linter.yml)
[![Go](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml)

Konvertiert Mailanhänge nach LaTeX.

Der Bot ist in Go geschrieben und hat zwei Betriebsarten: Als normaler Lauf (`run`, auch ohne Unterbefehl) loggt er sich per IMAP ein, holt alle Mails ab, die seit einem Stichtag an eine konfigurierte Adresse geschickt wurden, speichert deren Anhänge und konvertiert sie – mehrfach parallel – zu LaTeX.
Als Daemon (`daemon`) beobachtet er das Postfach dauerhaft und beantwortet jede neue E-Mail automatisch mit den konvertierten Anhängen – an die Adresse, an die die Mail selbst gerichtet war.

## Download

Fertige Programme für Windows, macOS und Linux gibt es auf der [Releases-Seite](https://github.com/AVFrisia/frisenbrief-bot/releases/latest). Die Beschreibung des Releases erklärt, welche Datei für welches System gedacht ist und was beim ersten Start zu beachten ist. Gebaut werden die Pakete bei jedem Release automatisch von GitHub Actions (`.github/workflows/release.yml`).

## Nutzung

```console
[johannes@kirby frisenbrief-bot]$ go run ./cmd/frisenbrief-bot -h
Usage of frisenbrief-bot:
  -all
        process every mail without applying the filter
  -date string
        date from which mails are processed (normally the start of the semester)
  -debug
        print debug messages and the IMAP traffic (password is masked)
  -email string
        mail account (address)
  -folder string
        IMAP folder to search (empty = all folders)
  -host string
        IMAP server to scan
  -output string
        output folder for the LaTeX files (default "output")
  -password string
        account password (alternatively the environment variable IMAP_PASSWORD)
  -sent-to string
        address the mails must name to be processed (empty = every mail with attachments)
  -verbose
        print structured messages for every step
        print structured messages for every step
  -version
        print the version and exit
```

Wenn keine Argumente gegeben sind, wird interaktiv angefragt. Das Passwort wird dabei nicht mitgeechoed. Für Skripte und Container lässt sich das Passwort alternativ über die Umgebungsvariable `IMAP_PASSWORD` setzen – so landet es weder in der Shell-History noch in der Prozessliste.

Standardmäßig durchsucht der Bot **alle Ordner** des Postfachs – auch die, in die Frisenbrief-E-Mails per Filterregel einsortiert wurden. Mit `--folder` lässt sich die Suche auf einen Ordner beschränken (z. B. `--folder INBOX`).

Der Filter (`--sent-to`, `--date`) wird vom Bot selbst angewendet, nachdem die Kopfzeilen aller Mails geladen wurden – so funktioniert er unabhängig von der Such-Implementierung des Servers und prüft `To`, `Cc`, `Delivered-To` und verwandte Kopfzeilen. Ein leerer `--sent-to` schaltet die Empfängerprüfung ab; `--date` bleibt wirksam.
Mit `--all` entfällt der Filter komplett. Mit `--debug` werden zusätzlich alle Filterentscheidungen protokolliert (jede verworfene Mail mit Begründung) sowie der gesamte IMAP-Verkehr.

## Daemon

Der Unterbefehl `daemon` macht aus dem Bot einen Dienst: Er beobachtet die konfigurierten IMAP-Ordner dauerhaft, konvertiert die Anhänge jeder neuen E-Mail und **beantwortet die E-Mail direkt an die Adresse, an die sie gerichtet war** – die Originale inklusive, plus die erzeugten LaTeX-Dateien. Schreibt jemand an eine Gruppen-Adresse, die der Bot im Auge hat, geht die Antwort genau dorthin zurück; so landet die aufbereitete Mail automatisch bei allen, die diese Adresse abonnieren. Mit `--recipient` lässt sich stattdessen jede Antwort an eine feste Adresse schicken.

```console
[johannes@kirby frisenbrief-bot]$ frisenbrief-bot daemon -h
Usage of frisenbrief-bot daemon:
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

Wie das funktioniert:

- **Neue Mails** werden über die IMAP-IDLE-Erweiterung gemeldet; spätestens nach `--interval` schaut der Bot von sich aus nochmal nach (Server ohne IDLE fragen nur zyklisch).
- **Nichts doppelt, nichts verloren:** Der Bot merkt sich pro Ordner die höchste verarbeitete UID in der `--state`-Datei. Eine Mail gilt erst als erledigt, wenn sie erfolgreich weitergeleitet wurde — eine fehlgeschlagene Zustellung wird automatisch wiederholt.
  Beim ersten Start (oder nachdem der Ordner auf dem Server neu angelegt wurde) beginnt der Daemon bei *jetzt*: Alles, was vorher angekommen ist, wird nicht nachgereicht; dafür gibt es den normalen Lauf (`frisenbrief-bot run …`).
- **Das Passwort wird wiederverwendet:** Versand läuft über denselben Server und denselben Account wie der Abruf (SMTP, Port 587 mit STARTTLS bzw. 465 mit implizitem TLS). Die weitergeleitete Mail wird als Antwort auf die Original-Mail aufgebaut (`In-Reply-To`/`References`), Antworten gehen per `Reply-To` an die ursprüngliche Absenderin bzw. den ursprünglichen Absender. Mit `--name` erhält die Absenderzeile einen Anzeigenamen (`Frisenbrief-Bot <frisenbrief@avfrisia.de>`), ohne Flag steht dort nur die Adresse.
- **Keine Antwort-Schleifen:** Der Bot beantwortet weder seine eigenen Mails wieder noch automatisch erzeugte (`Auto-Submitted`-Kopfzeile, RFC 3834, etwa Abwesenheitsnotizen) — beides würde sonst endlos wieder beantwortet. Ohne Empfänger in den Kopfzeilen wird eine Mail übersprungen und als erledigt markiert.
- **Gezielt zuhören:** Landen in einem beobachteten Ordner auch fremde Mails (Newsletter, von Menschen weitergeleitete Mails mit alter Empfängerzeile), beantwortet der Bot sie ohne Filter an ihre eigene Empfängeradresse. Mit `--sent-to` verarbeitet er nur Mails, die diese Adresse nennen, und schickt die Antwort dorthin.
- **Umgebungsvariablen statt Flags:** `--host`, `--email` und `--password` können auch über `IMAP_HOST`, `IMAP_EMAIL` und `IMAP_PASSWORD` gesetzt werden — Flags gewinnen. Genau so ist die systemd-Einheit unten konfiguriert. Der Daemon protokolliert jeden Schritt auf Info-Ebene; `--debug` schaltet zusätzlich die Debug-Meldungen frei.

### Als systemd-Dienst installieren

Im Repository liegt `frisenbrief-bot.service`. Vorgehen:

```console
[johannes@kirby frisenbrief-bot]$ sudo useradd --system --home /var/lib/frisenbrief-bot frisenbrief
[johannes@kirby frisenbrief-bot]$ sudo mkdir -p /var/lib/frisenbrief-bot /etc/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ sudo chown frisenbrief:frisenbrief /var/lib/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ sudo tee /etc/frisenbrief-bot/frisenbrief-bot.env >/dev/null <<'EOF'
IMAP_HOST=mail.example.org
IMAP_EMAIL=bot@avfrisia.de
IMAP_PASSWORD=…geheim…
EOF
[johannes@kirby frisenbrief-bot]$ sudo chmod 600 /etc/frisenbrief-bot/frisenbrief-bot.env
[johannes@kirby frisenbrief-bot]$ sudo cp frisenbrief-bot.service /etc/systemd/system/
[johannes@kirby frisenbrief-bot]$ sudo systemctl daemon-reload
[johannes@kirby frisenbrief-bot]$ sudo systemctl enable --now frisenbrief-bot.service
```

Die Einheit startet den Daemon mit `--state /var/lib/frisenbrief-bot/state.json`; Server, Account und Passwort kommen aus der Umgebungsdatei. Wer weitere Optionen braucht (etwa `--folders` oder `--recipient`), hängt sie per Drop-In an (`systemctl edit frisenbrief-bot`).
In der Einheit ist eine Standard-Härtung aktiv (Schreibzugriff nur auf das Zustandsverzeichnis, kein Privilegien-Wechsel, privates `/tmp`).

## Auf NixOS

Das Repository ist ein Flake mit fertigem NixOS-Modul. Einbindung in die eigene Konfiguration:

```nix
# flake.nix
inputs.frisenbrief-bot.url = "github:AVFrisia/frisenbrief-bot";

# nixosConfigurations.<name>
modules = [ inputs.frisenbrief-bot.nixosModules.default ];

services.frisenbrief-bot = {
  enable = true;
  environmentFile = "/run/secrets/frisenbrief-bot.env"; # IMAP_HOST= / IMAP_EMAIL= / IMAP_PASSWORD=
  host = "mail.avfrisia.de";
  email = "bot@avfrisia.de";
};
```

Das Modul startet den Daemon als systemd-Dienst mit dynamischem Benutzer und Zustandsverzeichnis unter `/var/lib/frisenbrief-bot`, legt die Konverter (`pandoc`, `antiword`, `pdftotext`, `latexindent`) auf den Dienst-PATH und übernimmt dieselbe Härtung wie die mitgelieferte Unit.
`environmentFile` ist Pflicht und darf genau das Format aus dem Abschnitt Daemon verwenden — Flags aus den Optionen (`host`, `email`, …) gewinnen wie auf der Kommandozeile. Die weiteren Optionen (`sentTo`, `recipient`, `folders`, `interval`, `smtpPort`, `statePath`, `debug`, `extraOptions`) folgen den Flags des Daemons.

Das Paket lässt sich auch ohne Modul bauen: `nix build github:AVFrisia/frisenbrief-bot#frisenbrief-bot` (bzw. `nix build .#frisenbrief-bot` im geklonten Repository). `nix flake check` im Repository prüft Paket, Modul-Erzeugung und die Konverter-Kette.

## Konsolenausgabe

Während des Laufs zeigt eine einzige Statuszeile mit Spinner an, was der Bot gerade macht – vom Verbinden über das Durchsuchen der Ordner und das Herunterladen der Mails bis zur Konvertierung und Formatierung einzelner Dateien. Warnungen und Fehler erscheinen jederzeit sauber über der Statuszeile.

Standardmäßig ist das alles: strukturierte Meldungen zu jedem Schritt gibt es nur mit `--verbose`. `--debug` schaltet zusätzlich die Debug-Ebene frei (inklusive der Filterentscheidungen und des IMAP-Verkehrs); in diesem Modus wird der Spinner ausgeblendet, damit der Rohverkehr lesbar bleibt.
Ohne Terminal (z. B. in CI oder bei einer Umleitung) bleibt der Spinner unsichtbar und es erscheinen nur Meldungen. Am Ende gibt es eine Zusammenfassung, z. B.:

```console
Fertig: 25 E-Mails, 38 LaTeX-Dateien in output (1m12s)
```

## Ausgabe

LaTeX-Dateien werden im `output`-Ordner nach Absender und Betreff sortiert. Für jede Mail wird (falls Lesen erfolgreich) ein Ordner `original` erstellt, mit allen Originalanhängen.

Konvertierte LaTeX-Dateien werden automatisch auf Sonderzeichen und ordentliche Zeilenlänge formatiert (`latexindent`).

### Konvertierung

| Dateityp | Werkzeug |
| --- | --- |
| `.docx`, `.odt`, `.rtf`, `.html`, `.md`, … | [pandoc](https://pandoc.org) |
| `.tex` | unverändert übernommen |
| `.txt` | Zeichensatzerkennung (Windows-1252 & Co.) + LaTeX-Escaping |
| `.pdf` | `pdftotext` (poppler-utils) |
| alte `.doc` | `antiword` |

Anhänge, für die kein Konverter passt, bleiben als Original erhalten. Bilder, die in Word-/PDF-Dateien eingebettet sind, werden nicht extrahiert – im Zweifelsfall immer die kopierten Originaldateien oder Mails selber überprüfen!

## In Docker ausführen

Mit Docker können alle Abhängigkeiten isoliert installiert und der Bot ausgeführt werden.

### Image Bauen

Das Image wird mit jeder Änderung automatisch neu gebaut und als GitHub-Package veröffentlicht.

```console
[johannes@kirby workflows]$ docker pull ghcr.io/avfrisia/frisenbrief-bot:main
main: Pulling from av-frisia/frisenbrief-bot
...
Status: Downloaded newer image for ghcr.io/av-frisia/frisenbrief-bot:main
ghcr.io/av-frisia/frisenbrief-bot:main
```

Ansonsten kann das Image auch wie gewohnt lokal mit `docker build .` gebaut werden.

### Image Ausführen

Beispiel unter Linux:

```console
[johannes@kirby frisenbrief-bot]$ docker run -it -v $(pwd)/artikel:/usr/src/app/output:z ghcr.io/avfrisia/frisenbrief-bot:main
IMAP server: mail.stud.uni-hannover.de
Email: johannes.arnold@stud.uni-hannover.de
Password:
Since date (YYYY-MM-DD): 2021-10-01
```

- `-it` erlaubt es, den Bot die Standardein- und Ausgaben zu verwenden. Diese werden benötigt, wenn die Flags `--host`, etc. nicht verwendet werden.
- `-v $(pwd)/artikel:/usr/src/app/output` bindet einen Ordner `artikel` an den im Image vorhandenen `/usr/src/app/output`-Ordner, welcher Ziel der Ausgabe im Image ist.

*Der Container läuft aus Sicherheitsgründen als unprivilegierter Benutzer `frisia` (UID 1000). Der eingebundene Ausgabeordner muss daher für diese UID schreibbar sein – bei einem auf dem Host mit dem eigenen Benutzer erstellten Ordner ist das meist der Fall.*

*Hinweis:* Bei manchen Systemen mit SELinux wird die [z-Flag gebraucht](https://docs.docker.com/storage/bind-mounts/#configure-the-selinux-label).

## Installation

Der Bot braucht für die Konvertierung externe Programme: `pandoc`, `antiword`, `pdftotext` (poppler-utils) und `latexindent` (texlive-extra-utils). Sie sind alle im Docker-Image enthalten.

Alternativ den Bot direkt bauen – es genügt eine Go-Toolchain (≥ 1.26):

```console
[johannes@kirby frisenbrief-bot]$ go build ./cmd/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ ./frisenbrief-bot --host mail.stud.uni-hannover.de --email johannes.arnold@stud.uni-hannover.de --date 2021-10-01
```

## Entwicklung

```console
[johannes@kirby frisenbrief-bot]$ go test ./...
[johannes@kirby frisenbrief-bot]$ go vet ./...
```
