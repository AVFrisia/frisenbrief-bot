// Command frisenbrief-bot converts mail attachments to LaTeX.
//
// Without a subcommand it fetches the mails sent to the Frisenbrief
// address since a given date from an IMAP server, saves their attachments
// and converts them to LaTeX files sorted by sender and subject. Run as
// "frisenbrief-bot daemon", it instead watches the inbox, converts every
// new Frisenbrief and forwards the result to the shared inbox.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/AVFrisia/frisenbrief-bot/internal/cli"
	"github.com/AVFrisia/frisenbrief-bot/internal/daemon"
	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
	"github.com/AVFrisia/frisenbrief-bot/internal/forward"
	"github.com/AVFrisia/frisenbrief-bot/internal/process"
	"github.com/AVFrisia/frisenbrief-bot/internal/state"
	"github.com/AVFrisia/frisenbrief-bot/internal/ui"
)

// conversionWorkers is how many mails are converted in parallel. The heavy
// work happens in subprocesses (pandoc, latexindent), so a small pool
// already saturates a machine.
const conversionWorkers = 4

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, cli.ErrVersion) && !errors.Is(err, flag.ErrHelp) {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

// run dispatches to the subcommand: "daemon" runs the service, "run" (or
// no subcommand) the one-off pipeline.
func run(args []string) error {
	command, rest, err := cli.Split(args)
	if err != nil {
		return err
	}
	if command == cli.CommandDaemon {
		return runDaemon(rest)
	}
	return runOnce(rest)
}

// runOnce wires the one-off pipeline together: fetch streams messages
// from IMAP, a worker pool converts their attachments and runs
// latexindent over each finished LaTeX file.
func runOnce(args []string) error {
	opts, err := cli.Parse(args, os.Stdin, os.Stderr)
	if err != nil {
		return err
	}
	start := time.Now()

	// One spinner drives the whole console: the pipeline packages
	// announce their current activity through it, and log output is
	// routed around the spinner line. In --debug mode the raw IMAP
	// traffic would fight with the spinner, so it stays off.
	status := ui.New(os.Stderr)
	ui.Use(status)
	initLogging(status.Writer(), logLevel(opts.Verbose, opts.Debug))
	defer status.Stop() // leaves a clean line on every error path

	if !opts.Debug {
		status.Start(fmt.Sprintf("Verbinde mit %s …", opts.Host))
	}
	if err := os.MkdirAll(opts.Output, 0o755); err != nil {
		return fmt.Errorf("Ausgabeordner konnte nicht erstellt werden: %w", err)
	}

	// Ctrl-C or SIGTERM end the run at the next batch boundary; the
	// loop below restores the default signal behavior after the first
	// signal, so a second one kills the process the hard way.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
	g, ctx := errgroup.WithContext(ctx)
	messages := make(chan *fetch.Message)
	var delivered int // messages that reached the converter
	g.Go(func() error {
		defer close(messages)
		n, err := fetch.Stream(ctx, fetch.Options{
			Host:     opts.Host,
			Email:    opts.Email,
			Password: opts.Password,
			SentTo:   opts.SentTo,
			Since:    opts.Since,
			Folder:   opts.Folder,
			All:      opts.All,
			Debug:    opts.Debug,
		}, messages)
		delivered = n
		return err
	})
	texFiles := process.Stream(ctx, messages, opts.Output, conversionWorkers)
	var texFilesCount int
	g.Go(func() error {
		for range texFiles {
			texFilesCount++
			ui.Add(1)
		}
		return nil
	})
	if err := g.Wait(); err != nil {
		if errors.Is(err, context.Canceled) {
			return errors.New("Abgebrochen: Signal empfangen")
		}
		// The deferred Stop clears the spinner line before main prints
		// the error.
		return fmt.Errorf("Abruf abgebrochen: %w", err)
	}
	status.Stop() // the summary must not race the spinner
	printSummary(os.Stderr, delivered, texFilesCount, opts.Output, time.Since(start))
	return nil
}

// runDaemon wires the service mode together: a state store for the
// per-folder progress, an SMTP sender and one watcher per folder.
func runDaemon(args []string) error {
	opts, err := cli.ParseDaemon(args, os.Stderr)
	if err != nil {
		return err
	}
	// The daemon logs every step at Info level: mails are rare, so the
	// log stays quiet enough to run unfiltered in the journal.
	level := slog.LevelInfo
	if opts.Debug {
		level = slog.LevelDebug
	}
	initLogging(os.Stderr, level)
	slog.Info("Daemon gestartet", "version", cli.Version,
		"ordner", strings.Join(opts.Folders, ", "), "intervall", opts.Interval)

	store, err := state.Load(opts.StatePath)
	if err != nil {
		return err
	}
	// A state file that cannot be written silently voids the guarantee
	// that no mail is forwarded twice: after every restart, everything
	// since the last successful save would go out again. Fail fast
	// instead of silently misbehaving.
	if err := store.Save(); err != nil {
		return fmt.Errorf("Zustandsdatei %s ist nicht beschreibbar: %w", opts.StatePath, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// As in the one-off run: the first signal ends the daemon at the
	// next safe point, a second one restores the default behavior and
	// kills the process the hard way.
	go func() {
		<-ctx.Done()
		stop()
	}()

	sender := forward.New(opts.Host, opts.SMTPPort, opts.Email, opts.Password)
	d := daemon.New(daemon.Options{
		Host:      opts.Host,
		Email:     opts.Email,
		Password:  opts.Password,
		SentTo:    opts.SentTo,
		Recipient: opts.Recipient,
		Folders:   opts.Folders,
		Interval:  opts.Interval,
		Debug:     opts.Debug,
	}, store, sender)
	if err := d.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("Daemon beendet: %w", err)
	}
	slog.Info("Daemon beendet")
	return nil
}

// initLogging installs the default logger on out. Warnings and errors
// always show; the structured per-step messages only appear at Info, and
// --debug adds the Debug level on top.
func initLogging(out io.Writer, level slog.Level) {
	slog.SetDefault(slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level})))
}

// logLevel maps the one-off pipeline's verbosity flags onto levels.
func logLevel(verbose, debug bool) slog.Level {
	switch {
	case debug:
		return slog.LevelDebug
	case verbose:
		return slog.LevelInfo
	default:
		return slog.LevelWarn
	}
}

// printSummary writes the one-line result the user sees after the
// spinner is gone.
func printSummary(out io.Writer, mails, tex int, output string, took time.Duration) {
	_, _ = fmt.Fprintf(out, "Fertig: %s, %s in %s (%s)\n",
		plural(mails, "E-Mail", "E-Mails"),
		plural(tex, "LaTeX-Datei", "LaTeX-Dateien"),
		output, took.Round(time.Second))
}

// plural formats a count with the matching German noun form.
func plural(n int, singular, pluralForm string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", n, pluralForm)
}
