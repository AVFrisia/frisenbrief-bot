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

// envHost and envEmail complete the same pattern for the daemon's
// non-secret configuration, so a systemd unit can keep everything in its
// environment file. Flags win over all three.
const (
	envHost  = "IMAP_HOST"
	envEmail = "IMAP_EMAIL"
)

// Command names accepted on the command line.
const (
	// CommandRun is the one-off pipeline: fetch everything since a date,
	// convert it and write the LaTeX files to the output folder.
	CommandRun = "run"
	// CommandDaemon is the service mode: watch the configured folders,
	// convert every new Frisenbrief and forward it to the shared inbox.
	CommandDaemon = "daemon"
)

// defaults of the daemon flags. The state file lives next to the working
// directory so a systemd unit can point --state at /var/lib explicitly.
const (
	defaultInterval  = 5 * time.Minute
	defaultSMTPPort  = 587
	defaultStatePath = "frisenbrief-bot.state.json"
)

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

// Split splits args into a subcommand and the flags that follow it. The
// one-off pipeline is the default: it runs when the first argument is
// missing, a flag or "run". An unknown non-flag argument is rejected —
// silently running the one-off pipeline over a typo like "daemn" would
// surprise the caller.
func Split(args []string) (string, []string, error) {
	if len(args) == 0 {
		return CommandRun, args, nil
	}
	switch args[0] {
	case CommandRun:
		return CommandRun, args[1:], nil
	case CommandDaemon:
		return CommandDaemon, args[1:], nil
	}
	if strings.HasPrefix(args[0], "-") {
		return CommandRun, args, nil
	}
	return "", nil, fmt.Errorf("unbekannter Unterbefehl %q – verfügbar sind %q und %q",
		args[0], CommandRun, CommandDaemon)
}

// DaemonOptions holds everything the daemon needs to run continuously.
type DaemonOptions struct {
	Host     string
	Email    string
	Password string
	// SentTo is the address an incoming mail must name to be processed.
	SentTo string
	// Recipient is the address the converted mail is forwarded to.
	Recipient string
	// Folders are the IMAP folders watched for new mail.
	Folders []string
	// Interval is how often new mail is polled at the latest; between
	// polls the IMAP IDLE extension reports new mail immediately.
	Interval time.Duration
	// SMTPPort is the SMTP port of the same server the IMAP account is
	// on: 587 speaks STARTTLS, 465 implicit TLS.
	SMTPPort int
	// StatePath is the file keeping the per-folder progress across
	// restarts, so no mail is forwarded twice.
	StatePath string
	Debug     bool
}

// ParseDaemon interprets the daemon flags. Unlike the one-off pipeline it
// never prompts: a service must start without a terminal. Missing values
// are reported as an error instead.
func ParseDaemon(args []string, out io.Writer) (DaemonOptions, error) {
	fs := flag.NewFlagSet("frisenbrief-bot daemon", flag.ContinueOnError)
	fs.SetOutput(out)

	var opts DaemonOptions
	var folders string
	fs.StringVar(&opts.Host, "host", "", "E-Mail Server (IMAP und SMTP) der benutzt wird (alternativ Umgebungsvariable "+envHost+")")
	fs.StringVar(&opts.Email, "email", "", "E-Mail Nutzer (Adresse) (alternativ Umgebungsvariable "+envEmail+")")
	fs.StringVar(&opts.Password, "passwort", "", "Passwort des Kontos (alternativ Umgebungsvariable "+envPassword+")")
	fs.StringVar(&opts.SentTo, "sent-to", defaultSentTo, "Adresse, an die die Frisenbriefe geschickt wurden")
	fs.StringVar(&opts.Recipient, "empfaenger", "", "Adresse, an die die konvertierten E-Mails geschickt werden (leer = wie --sent-to)")
	fs.StringVar(&folders, "folders", "INBOX", "IMAP-Ordner, die beobachtet werden (durch Komma getrennt)")
	fs.DurationVar(&opts.Interval, "intervall", defaultInterval, "spätestens nach dieser Zeit wird neu nach E-Mails gesucht (z. B. 5m)")
	fs.IntVar(&opts.SMTPPort, "smtp-port", defaultSMTPPort, "SMTP-Port des Servers (587 mit STARTTLS, 465 mit implizitem TLS)")
	fs.StringVar(&opts.StatePath, "state", defaultStatePath, "Datei, in der der verarbeitete Stand jedes Ordners gespeichert wird")
	fs.BoolVar(&opts.Debug, "debug", false, "gibt Debug-Meldungen und den IMAP-Verkehr aus (Passwort wird geschwärzt)")
	version := fs.Bool("version", false, "gibt die Version aus und beendet sich")

	if err := fs.Parse(args); err != nil {
		return DaemonOptions{}, err
	}
	if *version {
		_, _ = fmt.Fprintf(out, "frisenbrief-bot %s\n", Version)
		return DaemonOptions{}, ErrVersion
	}

	if opts.Host == "" {
		opts.Host = os.Getenv(envHost)
	}
	if opts.Email == "" {
		opts.Email = os.Getenv(envEmail)
	}
	if opts.Password == "" {
		opts.Password = os.Getenv(envPassword)
	}

	var missing []string
	if opts.Host == "" {
		missing = append(missing, "--host")
	}
	if opts.Email == "" {
		missing = append(missing, "--email")
	}
	if opts.Password == "" {
		missing = append(missing, "--passwort")
	}
	if len(missing) > 0 {
		return DaemonOptions{}, fmt.Errorf(
			"Der Daemon läuft ohne Eingaben: bitte %s angeben (alternativ die Umgebungsvariablen %s, %s und %s)",
			strings.Join(missing, ", "), envHost, envEmail, envPassword)
	}
	if opts.SMTPPort <= 0 || opts.SMTPPort > 65535 {
		return DaemonOptions{}, fmt.Errorf("Der SMTP-Port muss zwischen 1 und 65535 liegen, ist aber %d", opts.SMTPPort)
	}
	if opts.Interval <= 0 {
		return DaemonOptions{}, fmt.Errorf("Der Abruf-Intervall muss größer als 0 sein, ist aber %s", opts.Interval)
	}
	opts.Folders = parseFolders(folders)
	if len(opts.Folders) == 0 {
		return DaemonOptions{}, errors.New("Es wurde kein IMAP-Ordner angegeben")
	}
	if opts.Recipient == "" {
		opts.Recipient = opts.SentTo
	}
	return opts, nil
}

// parseFolders splits a comma-separated folder list and drops the empty
// entries. Folder names are case-sensitive in IMAP and kept as written.
func parseFolders(s string) []string {
	var folders []string
	for _, folder := range strings.Split(s, ",") {
		if folder = strings.TrimSpace(folder); folder != "" {
			folders = append(folders, folder)
		}
	}
	return folders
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
