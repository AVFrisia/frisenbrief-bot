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

// envPassword lets scripts and containers provide the password without
// putting it on the command line, where ps and the shell history would
// expose it. It is only consulted when --password is unset.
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
	var date string
	fs.StringVar(&opts.Host, "host", "", "IMAP server to scan")
	fs.StringVar(&opts.Email, "email", "", "mail account (address)")
	fs.StringVar(&opts.Password, "password", "", "account password (alternatively the environment variable "+envPassword+")")
	fs.StringVar(&opts.SentTo, "sent-to", "", "address the mails must name to be processed (empty = every mail with attachments)")
	fs.StringVar(&opts.Output, "output", "output", "output folder for the LaTeX files")
	fs.StringVar(&opts.Folder, "folder", "", "IMAP folder to search (empty = all folders)")
	fs.StringVar(&date, "date", "", "date from which mails are processed (normally the start of the semester)")
	fs.BoolVar(&opts.All, "all", false, "process every mail without applying the filter")
	fs.BoolVar(&opts.Verbose, "verbose", false, "print structured messages for every step")
	fs.BoolVar(&opts.Debug, "debug", false, "print debug messages and the IMAP traffic (password is masked)")
	version := fs.Bool("version", false, "print the version and exit")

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
	prompt(&opts.Host, "IMAP server: ", in, reader, out, false)
	prompt(&opts.Email, "Email: ", in, reader, out, false)
	prompt(&opts.Password, "Password: ", in, reader, out, true)
	prompt(&date, "Since date (YYYY-MM-DD): ", in, reader, out, false)

	since, err := parseDate(date)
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
	return "", nil, fmt.Errorf("unknown subcommand %q – available are %q and %q",
		args[0], CommandRun, CommandDaemon)
}

// DaemonOptions holds everything the daemon needs to run continuously.
type DaemonOptions struct {
	Host     string
	Email    string
	Password string
	// Name is the display name rendered next to the sender address in
	// the outgoing mails, as "Name <address>". Empty sends only the
	// address.
	Name string
	// SentTo is the address an incoming mail must name to be processed.
	// Empty disables the check: every mail is processed.
	SentTo string
	// Recipient is the address every converted mail is forwarded to.
	// Empty derives the target from each mail's own recipient headers.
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
	fs.StringVar(&opts.Host, "host", "", "mail server (IMAP and SMTP) to use (alternatively the environment variable "+envHost+")")
	fs.StringVar(&opts.Email, "email", "", "mail account (address) (alternatively the environment variable "+envEmail+")")
	fs.StringVar(&opts.Password, "password", "", "account password (alternatively the environment variable "+envPassword+")")
	fs.StringVar(&opts.Name, "name", "", "display name for the outgoing mails (empty = only the address)")
	fs.StringVar(&opts.SentTo, "sent-to", "", "address an incoming mail must name to be processed (empty = every mail is processed)")
	fs.StringVar(&opts.Recipient, "recipient", "", "address the converted mails are sent to (empty = the mail's own recipient address)")
	fs.StringVar(&folders, "folders", "INBOX", "IMAP folders to watch (comma-separated)")
	fs.DurationVar(&opts.Interval, "interval", defaultInterval, "new mail is checked at the latest after this time (e.g. 5m)")
	fs.IntVar(&opts.SMTPPort, "smtp-port", defaultSMTPPort, "SMTP port of the server (587 with STARTTLS, 465 with implicit TLS)")
	fs.StringVar(&opts.StatePath, "state", defaultStatePath, "file where the processed state of every folder is kept")
	fs.BoolVar(&opts.Debug, "debug", false, "print debug messages and the IMAP traffic (password is masked)")
	version := fs.Bool("version", false, "print the version and exit")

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
		missing = append(missing, "--password")
	}
	if len(missing) > 0 {
		return DaemonOptions{}, fmt.Errorf(
			"the daemon runs without input: please provide %s (alternatively the environment variables %s, %s and %s)",
			strings.Join(missing, ", "), envHost, envEmail, envPassword)
	}
	if opts.SMTPPort <= 0 || opts.SMTPPort > 65535 {
		return DaemonOptions{}, fmt.Errorf("the SMTP port must be between 1 and 65535, but is %d", opts.SMTPPort)
	}
	if opts.Interval <= 0 {
		return DaemonOptions{}, fmt.Errorf("the poll interval must be greater than 0, but is %s", opts.Interval)
	}
	opts.Folders = parseFolders(folders)
	if len(opts.Folders) == 0 {
		return DaemonOptions{}, errors.New("no IMAP folder was given")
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

// parseDate parses an ISO date (YYYY-MM-DD).
func parseDate(s string) (time.Time, error) {
	d, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q, expected YYYY-MM-DD", s)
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
