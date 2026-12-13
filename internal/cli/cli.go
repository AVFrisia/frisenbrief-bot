// Package cli parses command-line arguments and asks interactively for
// anything the caller left out.
package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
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

// envPassword lets scripts and containers provide the password without
// putting it on the command line, where ps and the shell history would
// expose it. It is only consulted when --passwort is unset.
const envPassword = "IMAP_PASSWORD"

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
	// Verbose shows the structured log messages for every step. Without
	// it only the spinner, warnings and errors are printed.
	Verbose bool
	Debug   bool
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
	fs.StringVar(&opts.Password, "passwort", "", "Passwort des Kontos (alternativ Umgebungsvariable "+envPassword+")")
	fs.StringVar(&opts.SentTo, "sent-to", defaultSentTo, "Adresse, an die die Frisenbriefe geschickt wurden")
	fs.StringVar(&opts.Output, "output", "output", "Ausgabeordner für die LaTeX-Dateien")
	fs.StringVar(&opts.Folder, "folder", "", "IMAP-Ordner, der durchsucht wird (leer = alle Ordner)")
	fs.StringVar(&datum, "datum", "", "Datum, ab dem E-Mails gesucht werden. (Normalerweise Semesterbeginn)")
	fs.BoolVar(&opts.All, "all", false, "verarbeitet alle E-Mails, ohne die Filter anzuwenden")
	fs.BoolVar(&opts.Verbose, "verbose", false, "gibt strukturierte Meldungen zu jedem Schritt aus")
	fs.BoolVar(&opts.Debug, "debug", false, "gibt Debug-Meldungen und den IMAP-Verkehr aus (Passwort wird geschwärzt)")
	version := fs.Bool("version", false, "gibt die Version aus und beendet sich")

	if err := fs.Parse(args); err != nil {
		return Options{}, err
	}
	if *version {
		_, _ = fmt.Fprintf(out, "frisenbrief-bot %s\n", Version)
		return Options{}, ErrVersion
	}

	if opts.Password == "" {
		opts.Password = os.Getenv(envPassword)
	}

	reader := bufio.NewReader(in)
	prompt(&opts.Host, "IMAP Server: ", in, reader, out, false)
	prompt(&opts.Email, "E-Mail: ", in, reader, out, false)
	prompt(&opts.Password, "Password: ", in, reader, out, true)
	prompt(&datum, "Ab Datum (TT-MM-JJJJ): ", in, reader, out, false)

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
// raw is the underlying input, used to detect a terminal for hidden
// prompts; lines is the shared buffered reader that all prompts read
// their line from.
func prompt(target *string, label string, raw io.Reader, lines *bufio.Reader, out io.Writer, hidden bool) {
	if *target != "" {
		return
	}
	_, _ = fmt.Fprint(out, label)

	if hidden {
		if f, ok := raw.(interface{ Fd() uintptr }); ok && lines.Buffered() == 0 && term.IsTerminal(int(f.Fd())) {
			// A terminal: read the password without echoing it.
			// Buffered input (e.g. pasted lines) is read normally
			// instead, because ReadPassword reads straight from the
			// file descriptor and would block on input that is
			// already waiting in the buffer.
			if pw, err := term.ReadPassword(int(f.Fd())); err == nil {
				_, _ = fmt.Fprintln(out)
				*target = string(pw)
				return
			}
		}
	}

	line, _ := lines.ReadString('\n')
	*target = strings.TrimRight(line, "\r\n")
}
