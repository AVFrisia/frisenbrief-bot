# Frisenbrief-Bot

[![Lint Code Base](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/linter.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/linter.yml)
[![Go](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml/badge.svg)](https://github.com/AV-Frisia/frisenbrief-bot/actions/workflows/go.yml)

Konvertiert Mailanhänge nach LaTeX.

Der Bot ist in Go geschrieben: Er loggt sich per IMAP ein, holt alle Mails ab, die seit einem Stichtag an die Frisenbrief-Adresse geschickt wurden, speichert deren Anhänge und konvertiert sie – mehrfach parallel – zu LaTeX.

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
