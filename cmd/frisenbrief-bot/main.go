// Command frisenbrief-bot is the Frisenbrief bot service: it watches the
// configured IMAP folders, converts the attachments of every new mail to
// LaTeX and replies to the sender with the converted files attached.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/AVFrisia/frisenbrief-bot/internal/cli"
	"github.com/AVFrisia/frisenbrief-bot/internal/daemon"
	"github.com/AVFrisia/frisenbrief-bot/internal/forward"
	"github.com/AVFrisia/frisenbrief-bot/internal/llm"
	"github.com/AVFrisia/frisenbrief-bot/internal/state"
	"github.com/charmbracelet/log"
)

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, cli.ErrVersion) && !errors.Is(err, flag.ErrHelp) {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

// run dispatches to the subcommand: the daemon runs with or without the
// explicit "daemon" subcommand, an unknown word is an error.
func run(args []string) error {
	_, rest, err := cli.Split(args)
	if err != nil {
		return err
	}
	return runDaemon(rest)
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
	initLogging(level)
	slog.Info("daemon started", "version", cli.Version,
		"folders", strings.Join(opts.Folders, ", "), "interval", opts.Interval)

	store, err := state.Load(opts.StatePath)
	if err != nil {
		return err
	}
	// A state file that cannot be written silently voids the guarantee
	// that no mail is forwarded twice: after every restart, everything
	// since the last successful save would go out again. Fail fast
	// instead of silently misbehaving.
	if err := store.Save(); err != nil {
		return fmt.Errorf("state file %s is not writable: %w", opts.StatePath, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The first signal ends the daemon at the next safe point, a second
	// one restores the default behavior and kills the process the hard
	// way.
	go func() {
		<-ctx.Done()
		stop()
	}()

	sender := forward.New(opts.Host, opts.SMTPPort, opts.Email, opts.Password)
	// The LLM pass is built only when configured; a nil Improver in the
	// daemon disables it.
	var improver daemon.Improver
	if opts.LLMEndpoint != "" {
		improver = llm.New(llm.Config{
			Endpoint:        opts.LLMEndpoint,
			Model:           opts.LLMModel,
			APIKey:          opts.LLMAPIKey,
			Prompt:          opts.LLMPrompt,
			ReasoningEffort: opts.LLMReasoningEffort,
			MaxTokens:       opts.LLMMaxTokens,
		})
		slog.Info("LLM pass enabled", "endpoint", opts.LLMEndpoint, "model", opts.LLMModel,
			"reasoning-effort", opts.LLMReasoningEffort, "max-tokens", opts.LLMMaxTokens)
	}
	d := daemon.New(daemon.Options{
		Host:         opts.Host,
		Email:        opts.Email,
		Password:     opts.Password,
		Name:         opts.Name,
		SentTo:       opts.SentTo,
		Recipient:    opts.Recipient,
		BodyMinWords: opts.BodyMinWords,
		Improver:     improver,
		LLMModel:     opts.LLMModel,
		Folders:      opts.Folders,
		Interval:     opts.Interval,
		Debug:        opts.Debug,
	}, store, sender)
	if err := d.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("daemon exited: %w", err)
	}
	slog.Info("daemon stopped")
	return nil
}

// initLogging installs the charmbracelet logger as the slog default on
// stderr. Warnings and errors always show; the structured per-step
// messages appear at Info, and --debug adds the Debug level on top.
// The timestamp is left out: the journal and the terminal stamp the
// line themselves.
func initLogging(level slog.Level) {
	slog.SetDefault(slog.New(log.NewWithOptions(os.Stderr, log.Options{
		// charm's levels share slog's numeric scale.
		Level: log.Level(level),
	})))
}
