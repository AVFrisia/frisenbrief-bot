# Frisenbrief-Bot

[![Lint Code Base](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/linter.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/linter.yml)
[![Go](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml)

Konvertiert Mailanhänge nach LaTeX.

Der Bot ist in Go geschrieben und hat zwei Betriebsarten: Als normaler Lauf (`run`, auch ohne Unterbefehl) loggt er sich per IMAP ein, holt alle Mails ab, die seit einem Stichtag an die Frisenbrief-Adresse geschickt wurden, speichert deren Anhänge und konvertiert sie – mehrfach parallel – zu LaTeX. Als Daemon (`daemon`) beobachtet er das Postfach dauerhaft und leitet jede neue Frisenbrief-E-Mail mit den konvertierten Anhängen automatisch an die Gemeinschafts-Adresse zurück.

## Download

Fertige Programme für Windows, macOS und Linux gibt es auf der [Releases-Seite](https://github.com/AVFrisia/frisenbrief-bot/releases/latest). Die Beschreibung des Releases erklärt, welche Datei für welches System gedacht ist und was beim ersten Start zu beachten ist. Gebaut werden die Pakete bei jedem Release automatisch von GitHub Actions (`.github/workflows/release.yml`).

## Nutzung

```console
[johannes@kirby frisenbrief-bot]$ go run ./cmd/frisenbrief-bot -h
Usage of frisenbrief-bot:
  -all
        verarbeitet alle E-Mails, ohne die Filter anzuwenden
  -datum string
        Datum, ab dem E-Mails gesucht werden. (Normalerweise Semesterbeginn)
  -debug
        gibt Debug-Meldungen und den IMAP-Verkehr aus (Passwort wird geschwärzt)
  -email string
        E-Mail Nutzer (Adresse)
  -folder string
        IMAP-Ordner, der durchsucht wird (leer = alle Ordner)
  -host string
        E-Mail Server (IMAP) das gescannt wird
  -output string
        Ausgabeordner für die LaTeX-Dateien (default "output")
  -passwort string
        Passwort des Kontos (alternativ Umgebungsvariable IMAP_PASSWORD)
  -sent-to string
        Adresse, an die die Frisenbriefe geschickt wurden (default "frisenbrief@avfrisia.de")
  -verbose
        gibt strukturierte Meldungen zu jedem Schritt aus
  -version
        gibt die Version aus und beendet sich
```

Wenn keine Argumente gegeben sind, wird interaktiv angefragt. Das Passwort wird dabei nicht mitgeechoed. Für Skripte und Container lässt sich das Passwort alternativ über die Umgebungsvariable `IMAP_PASSWORD` setzen – so landet es weder in der Shell-History noch in der Prozessliste.

Standardmäßig durchsucht der Bot **alle Ordner** des Postfachs – auch die, in die Frisenbrief-E-Mails per Filterregel einsortiert wurden. Mit `--folder` lässt sich die Suche auf einen Ordner beschränken (z. B. `--folder INBOX`).

Der Filter (`--sent-to`, `--datum`) wird vom Bot selbst angewendet, nachdem die Kopfzeilen aller Mails geladen wurden – so funktioniert er unabhängig von der Such-Implementierung des Servers und prüft `To`, `Cc`, `Delivered-To` und verwandte Kopfzeilen.
Mit `--all` entfällt der Filter komplett. Mit `--debug` werden zusätzlich alle Filterentscheidungen protokolliert (jede verworfene Mail mit Begründung) sowie der gesamte IMAP-Verkehr.

## Daemon

Der Unterbefehl `daemon` macht aus dem Bot einen Dienst: Er beobachtet die konfigurierten IMAP-Ordner dauerhaft, konvertiert die Anhänge jeder neuen Frisenbrief-E-Mail und **leitet die E-Mail direkt an die Gemeinschafts-Adresse weiter** – die Originale inklusive, plus die erzeugten LaTeX-Dateien. So landet die aufbereitete Mail automatisch bei allen, die die gemeinsame Adresse abonnieren.

```console
[johannes@kirby frisenbrief-bot]$ frisenbrief-bot daemon -h
Usage of frisenbrief-bot daemon:
  -empfaenger string
        Adresse, an die die konvertierten E-Mails geschickt werden (leer = wie --sent-to)
  -email string
        E-Mail Nutzer (Adresse)
  -folders string
        IMAP-Ordner, die beobachtet werden (durch Komma getrennt) (default "INBOX")
  -host string
        E-Mail Server (IMAP und SMTP) der benutzt wird
  -intervall duration
        spätestens nach dieser Zeit wird neu nach E-Mails gesucht (z. B. 5m) (default 5m0s)
  -passwort string
        Passwort des Kontos (alternativ Umgebungsvariable IMAP_PASSWORD)
  -sent-to string
        Adresse, an die die Frisenbriefe geschickt wurden (default "frisenbrief@avfrisia.de")
  -smtp-port int
        SMTP-Port des Servers (587 mit STARTTLS, 465 mit implizitem TLS) (default 587)
  -state string
        Datei, in der der verarbeitete Stand jedes Ordners gespeichert wird (default "frisenbrief-bot.state.json")
  ...
```

Wie das funktioniert:

- **Neue Mails** werden über die IMAP-IDLE-Erweiterung gemeldet; spätestens nach `--intervall` schaut der Bot von sich aus nochmal nach (Server ohne IDLE fragen nur zyklisch).
- **Nichts doppelt, nichts verloren:** Der Bot merkt sich pro Ordner die höchste verarbeitete UID in der `--state`-Datei. Eine Mail gilt erst als erledigt, wenn sie erfolgreich weitergeleitet wurde — eine fehlgeschlagene Zustellung wird automatisch wiederholt. Beim ersten Start (oder nachdem der Ordner auf dem Server neu angelegt wurde) beginnt der Daemon bei *jetzt*: Alles, was vorher angekommen ist, wird nicht nachgereicht; dafür gibt es den normalen Lauf (`frisenbrief-bot run …`).
- **Das Passwort wird wiederverwendet:** Versand läuft über denselben Server und denselben Account wie der Abruf (SMTP, Port 587 mit STARTTLS bzw. 465 mit implizitem TLS). Die weitergeleitete Mail wird als Antwort auf die Original-Mail aufgebaut (`In-Reply-To`/`References`), Antworten gehen per `Reply-To` an die ursprüngliche Absenderin bzw. den ursprünglichen Absender.
- **Umgebungsvariablen statt Flags:** `--host`, `--email` und `--passwort` können auch über `IMAP_HOST`, `IMAP_EMAIL` und `IMAP_PASSWORD` gesetzt werden — Flags gewinnen. Genau so ist die systemd-Einheit unten konfiguriert. Der Daemon protokolliert jeden Schritt auf Info-Ebene; `--debug` schaltet zusätzlich die Debug-Meldungen frei.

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

Die Einheit startet den Daemon mit `--state /var/lib/frisenbrief-bot/state.json`; Server, Account und Passwort kommen aus der Umgebungsdatei. Wer weitere Optionen braucht (etwa `--folders` oder `--empfaenger`), hängt sie per Drop-In an (`systemctl edit frisenbrief-bot`). In der Einheit ist eine Standard-Härtung aktiv (Schreibzugriff nur auf das Zustandsverzeichnis, kein Privilegien-Wechsel, privates `/tmp`).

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

Das Modul startet den Daemon als systemd-Dienst mit dynamischem Benutzer und Zustandsverzeichnis unter `/var/lib/frisenbrief-bot`, legt die Konverter (`pandoc`, `antiword`, `pdftotext`, `latexindent`) auf den Dienst-PATH und übernimmt dieselbe Härtung wie die mitgelieferte Unit. `environmentFile` ist Pflicht und darf genau das Format aus dem Abschnitt Daemon verwenden — Flags aus den Optionen (`host`, `email`, …) gewinnen wie auf der Kommandozeile. Die weiteren Optionen (`sentTo`, `recipient`, `folders`, `interval`, `smtpPort`, `statePath`, `debug`, `extraOptions`) folgen den Flags des Daemons.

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
IMAP Server: mail.stud.uni-hannover.de
E-Mail: johannes.arnold@stud.uni-hannover.de
Password:
Ab Datum (TT-MM-JJJJ): 01-10-2021
```

- `-it` erlaubt es, den Bot die Standardein- und Ausgaben zu verwenden. Diese werden benötigt, wenn die Flags `--host`, etc. nicht verwendet werden.
- `-v $(pwd)/artikel:/usr/src/app/output` bindet einen Ordner `artikel` an den im Image vorhandenen `/usr/src/app/output`-Ordner, welcher Ziel der Ausgabe im Image ist.

_Der Container läuft aus Sicherheitsgründen als unprivilegierter Benutzer `frisia` (UID 1000). Der eingebundene Ausgabeordner muss daher für diese UID schreibbar sein – bei einem auf dem Host mit dem eigenen Benutzer erstellten Ordner ist das meist der Fall._

_Hinweis:_ Bei manchen Systemen mit SELinux wird die [z-Flag gebraucht](https://docs.docker.com/storage/bind-mounts/#configure-the-selinux-label).

## Installation

Der Bot braucht für die Konvertierung externe Programme: `pandoc`, `antiword`, `pdftotext` (poppler-utils) und `latexindent` (texlive-extra-utils). Sie sind alle im Docker-Image enthalten.

Alternativ den Bot direkt bauen – es genügt eine Go-Toolchain (≥ 1.26):

```console
[johannes@kirby frisenbrief-bot]$ go build ./cmd/frisenbrief-bot
[johannes@kirby frisenbrief-bot]$ ./frisenbrief-bot --host mail.stud.uni-hannover.de --email johannes.arnold@stud.uni-hannover.de --datum 01-10-2021
```

## Entwicklung

```console
[johannes@kirby frisenbrief-bot]$ go test ./...
[johannes@kirby frisenbrief-bot]$ go vet ./...
```
