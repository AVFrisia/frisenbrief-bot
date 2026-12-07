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
	"log/slog"
	"os"
	"time"

	"github.com/schollz/progressbar/v3"
	"golang.org/x/sync/errgroup"

	"github.com/AVFrisia/frisenbrief-bot/internal/cli"
	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
	"github.com/AVFrisia/frisenbrief-bot/internal/process"
)

// conversionWorkers is how many mails are converted in parallel. The heavy
// work happens in subprocesses (pandoc, latexindent), so a small pool
// already saturates a machine.
const conversionWorkers = 4

// initLogging installs the default logger on stderr, with debug messages
// enabled when debug is set.
func initLogging(debug bool) {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}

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
	initLogging(opts.Debug)

	if err := os.MkdirAll(opts.Output, 0o755); err != nil {
		return fmt.Errorf("Ausgabeordner konnte nicht erstellt werden: %w", err)
	}

	g, ctx := errgroup.WithContext(context.Background())

	messages := make(chan *fetch.Message)
	g.Go(func() error {
		defer close(messages)
		return fetch.Stream(ctx, fetch.Options{
			Host:     opts.Host,
			Email:    opts.Email,
			Password: opts.Password,
			SentTo:   opts.SentTo,
			Since:    opts.Since,
			Folder:   opts.Folder,
			All:      opts.All,
			Debug:    opts.Debug,
		}, messages)
	})

	texFiles := process.Stream(ctx, messages, opts.Output, conversionWorkers)

	g.Go(func() error {
		bar := progressbar.NewOptions64(-1,
			progressbar.OptionSetDescription("Konvertiere LaTeX"),
			progressbar.OptionSetWriter(os.Stderr),
			progressbar.OptionThrottle(100*time.Millisecond),
			progressbar.OptionSpinnerType(14),
		)
		defer bar.Finish()
		for range texFiles {
			bar.Add(1)
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return fmt.Errorf("Abruf abgebrochen: %w", err)
	}
	slog.Info("Fertig")
	return nil
}
