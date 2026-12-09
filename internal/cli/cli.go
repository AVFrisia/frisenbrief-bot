// Package cli parses command-line arguments and asks interactively for
// anything the caller left out.
package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/term"
)

// Version is printed by --version. Release builds set it with
// -ldflags "-X github.com/AVFrisia/frisenbrief-bot/internal/cli.Version=<version>"
// (GoReleaser, Docker); everything built by hand reports "dev".
var Version = "dev"

// ErrVersion is returned when --version was requested. The version has
// already been printed at that point; callers should treat it as success.
var ErrVersion = errors.New("version requested")

// defaultSentTo is the address the Frisenbrief submissions go to.
const defaultSentTo = "frisenbrief@avfrisia.de"

// Options holds everything the bot needs to run.
type Options struct {
	Host     string
	Email    string
	Password string
	SentTo   string
	Since    time.Time
	Output   string
	Folder   string
	All      bool
	Debug    bool
}

// Parse interprets args and returns the resulting options. Missing values
// are requested interactively: prompts go to out, input is read from in,
// and the password is read with echoing disabled when in is a terminal.
func Parse(args []string, in io.Reader, out io.Writer) (Options, error) {
	fs := flag.NewFlagSet("frisenbrief-bot", flag.ContinueOnError)
	fs.SetOutput(out)

	var opts Options
	var datum string
	fs.StringVar(&opts.Host, "host", "", "E-Mail Server (IMAP) das gescannt wird")
	fs.StringVar(&opts.Email, "email", "", "E-Mail Nutzer (Adresse)")
	fs.StringVar(&opts.Password, "passwort", "", "Passwort des Kontos")
	fs.StringVar(&opts.SentTo, "sent-to", defaultSentTo, "Adresse, an die die Frisenbriefe geschickt wurden")
	fs.StringVar(&opts.Output, "output", "output", "Ausgabeordner für die LaTeX-Dateien")
	fs.StringVar(&opts.Folder, "folder", "", "IMAP-Ordner, der durchsucht wird (leer = alle Ordner)")
	fs.StringVar(&datum, "datum", "", "Datum, ab dem E-Mails gesucht werden. (Normalerweise Semesterbeginn)")
	fs.BoolVar(&opts.All, "all", false, "verarbeitet alle E-Mails, ohne die Filter anzuwenden")
	fs.BoolVar(&opts.Debug, "debug", false, "gibt Debug-Meldungen und den IMAP-Verkehr aus (Passwort wird geschwärzt)")
	version := fs.Bool("version", false, "gibt die Version aus und beendet sich")

	if err := fs.Parse(args); err != nil {
		return Options{}, err
	}
	if *version {
		fmt.Fprintf(out, "frisenbrief-bot %s\n", Version)
		return Options{}, ErrVersion
	}

	reader := bufio.NewReader(in)
	prompt(&opts.Host, "IMAP Server: ", reader, out, false)
	prompt(&opts.Email, "E-Mail: ", reader, out, false)
	prompt(&opts.Password, "Password: ", reader, out, true)
	prompt(&datum, "Ab Datum (TT-MM-JJJJ): ", reader, out, false)

	since, err := parseDatum(datum)
	if err != nil {
		return Options{}, err
	}
	opts.Since = since
	return opts, nil
}

// parseDatum parses the German-style date DD-MM-YYYY.
func parseDatum(s string) (time.Time, error) {
	d, err := time.Parse("02-01-2006", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("ungültiges Datum %q, erwartet wird TT-MM-JJJJ", s)
	}
	return d, nil
}

// prompt fills target with a value read from in if it is still empty.
func prompt(target *string, label string, in io.Reader, out io.Writer, hidden bool) {
	if *target != "" {
		return
	}
	fmt.Fprint(out, label)

	if f, ok := in.(interface{ Fd() uintptr }); ok && hidden && term.IsTerminal(int(f.Fd())) {
		// *os.File: read the password without echoing it.
		pw, err := term.ReadPassword(int(f.Fd()))
		if err == nil {
			fmt.Fprintln(out)
			*target = string(pw)
			return
		}
	}

	line, _ := bufio.NewReader(in).ReadString('\n')
	*target = strings.TrimRight(line, "\r\n")
}
