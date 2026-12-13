// Command frisenbrief-bot converts mail attachments to LaTeX.
//
// It fetches the mails sent to the Frisenbrief address since a given date
// from an IMAP server, saves their attachments and converts them to
// LaTeX files sorted by sender and subject.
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
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/AVFrisia/frisenbrief-bot/internal/cli"
	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
	"github.com/AVFrisia/frisenbrief-bot/internal/process"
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

// run wires the pipeline together: fetch streams messages from IMAP, a
// worker pool converts their attachments and runs latexindent over each
// finished LaTeX file.
func run(args []string) error {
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
	initLogging(status.Writer(), opts)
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

// initLogging installs the default logger on out. Warnings and errors
// always show; the structured per-step messages only appear with
// --verbose, and --debug adds the Debug level on top.
func initLogging(out io.Writer, opts cli.Options) {
	level := slog.LevelWarn
	switch {
	case opts.Debug:
		level = slog.LevelDebug
	case opts.Verbose:
		level = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level})))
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
