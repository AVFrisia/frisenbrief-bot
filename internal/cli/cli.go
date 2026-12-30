// Package cli parses the daemon's command-line arguments. A service must
// start without a terminal: missing values are an error, never a prompt.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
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

// envLLM* complete the pattern for the optional LLM pass: the endpoint,
// model, prompt and tuning knobs are non-secret, the API key belongs
// next to the IMAP password in the environment file. Flags win over all
// of them.
const (
	envLLMEndpoint        = "LLM_ENDPOINT"
	envLLMModel           = "LLM_MODEL"
	envLLMAPIKey          = "LLM_API_KEY"
	envLLMPrompt          = "LLM_PROMPT"
	envLLMReasoningEffort = "LLM_REASONING_EFFORT"
	envLLMMaxTokens       = "LLM_MAX_TOKENS"
)

// CommandDaemon is the service mode: watch the configured folders,
// convert every new Frisenbrief and forward it to the shared inbox.
const CommandDaemon = "daemon"

// defaults of the daemon flags. The state file lives next to the working
// directory so a systemd unit can point --state at /var/lib explicitly.
const (
	defaultInterval     = 5 * time.Minute
	defaultSMTPPort     = 587
	defaultStatePath    = "frisenbrief-bot.state.json"
	defaultBodyMinWords = 100
)

// Split splits args into a subcommand and the flags that follow it. The
// daemon is the default: it runs when the first argument is missing, a
// flag or "daemon". An unknown non-flag argument is rejected — silently
// running the daemon over a typo like "daemn" would surprise the caller.
func Split(args []string) (string, []string, error) {
	if len(args) == 0 {
		return CommandDaemon, args, nil
	}
	if args[0] == CommandDaemon {
		return CommandDaemon, args[1:], nil
	}
	if strings.HasPrefix(args[0], "-") {
		return CommandDaemon, args, nil
	}
	return "", nil, fmt.Errorf("unknown subcommand %q – the only subcommand is %q",
		args[0], CommandDaemon)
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
	// BodyMinWords is the smallest mail body that counts as a
	// submission when the mail has no attachments: the body itself is
	// converted to LaTeX like an attachment would be. Zero disables the
	// body pass, so attachment-less mails are always skipped.
	BodyMinWords int
	// LLMEndpoint and LLMModel turn on the optional LLM pass: every
	// converted document is sent to the OpenAI-compatible endpoint and
	// the corrected answer replaces the text when it differs. Both must
	// be set together; empty disables the pass.
	LLMEndpoint string
	LLMModel    string
	// LLMAPIKey is the optional bearer token for the endpoint.
	LLMAPIKey string
	// LLMPrompt overrides the built-in system prompt; empty uses the
	// default.
	LLMPrompt string
	// LLMReasoningEffort is passed to the endpoint as reasoning_effort;
	// empty sends nothing and leaves the server default in place. The
	// supported values depend on the model.
	LLMReasoningEffort string
	// LLMMaxTokens caps the completion in tokens, reasoning tokens
	// included where the endpoint counts them; 0 sends nothing.
	LLMMaxTokens int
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

// ParseDaemon interprets the daemon flags. It never prompts: a service
// must start without a terminal. Missing values are reported as an error
// instead.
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
	fs.IntVar(&opts.BodyMinWords, "body-min-words", defaultBodyMinWords, "mail bodies with at least this many words are converted like attachments when the mail has no attachments (0 = off)")
	fs.StringVar(&opts.LLMEndpoint, "llm-endpoint", "", "base URL of an OpenAI-compatible endpoint for the optional grammar pass, e.g. https://api.openai.com/v1 (alternatively the environment variable "+envLLMEndpoint+")")
	fs.StringVar(&opts.LLMModel, "llm-model", "", "model identifier for the LLM pass (required with --llm-endpoint) (alternatively the environment variable "+envLLMModel+")")
	fs.StringVar(&opts.LLMAPIKey, "llm-api-key", "", "API key for the LLM endpoint (alternatively the environment variable "+envLLMAPIKey+")")
	fs.StringVar(&opts.LLMPrompt, "llm-prompt", "", "system prompt for the LLM pass (empty = built-in default) (alternatively the environment variable "+envLLMPrompt+")")
	fs.StringVar(&opts.LLMReasoningEffort, "llm-reasoning-effort", "", "reasoning effort for the LLM pass, e.g. none, low or high (empty = server default; on reasoning models the default can be expensive) (alternatively the environment variable "+envLLMReasoningEffort+")")
	fs.IntVar(&opts.LLMMaxTokens, "llm-max-tokens", 0, "token cap for the LLM answer, reasoning tokens included (0 = server default; OpenAI reasoning models reject a cap) (alternatively the environment variable "+envLLMMaxTokens+")")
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

	// Explicitly passed flags win over the environment file, including
	// an explicitly passed zero: for the token cap, zero is a meaning
	// ("server default"), not an unset value.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	if opts.Host == "" {
		opts.Host = os.Getenv(envHost)
	}
	if opts.Email == "" {
		opts.Email = os.Getenv(envEmail)
	}
	if opts.Password == "" {
		opts.Password = os.Getenv(envPassword)
	}
	if opts.LLMEndpoint == "" {
		opts.LLMEndpoint = os.Getenv(envLLMEndpoint)
	}
	if opts.LLMModel == "" {
		opts.LLMModel = os.Getenv(envLLMModel)
	}
	if opts.LLMAPIKey == "" {
		opts.LLMAPIKey = os.Getenv(envLLMAPIKey)
	}
	if opts.LLMPrompt == "" {
		opts.LLMPrompt = os.Getenv(envLLMPrompt)
	}
	if opts.LLMReasoningEffort == "" {
		opts.LLMReasoningEffort = os.Getenv(envLLMReasoningEffort)
	}
	if !set["llm-max-tokens"] && opts.LLMMaxTokens == 0 {
		if v := os.Getenv(envLLMMaxTokens); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return DaemonOptions{}, fmt.Errorf("%s must be a number of tokens, but is %q", envLLMMaxTokens, v)
			}
			opts.LLMMaxTokens = n
		}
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
	// A negative word threshold is a typo: 0 disables the body pass, a
	// positive number enables it.
	if opts.BodyMinWords < 0 {
		return DaemonOptions{}, fmt.Errorf("the body word threshold must not be negative, but is %d", opts.BodyMinWords)
	}
	// A negative token cap is a typo: 0 leaves the server default in
	// place, a positive number caps the completion.
	if opts.LLMMaxTokens < 0 {
		return DaemonOptions{}, fmt.Errorf("the LLM token cap must not be negative, but is %d", opts.LLMMaxTokens)
	}
	// The LLM pass is on only when endpoint and model are both set; one
	// without the other is a typo and must fail loudly instead of
	// silently running without a model or silently disabling the pass.
	if (opts.LLMEndpoint == "") != (opts.LLMModel == "") {
		return DaemonOptions{}, errors.New("--llm-endpoint and --llm-model must be set together: both enable the LLM pass, neither disables it")
	}
	// A scheme-less endpoint would only fail at the first incoming mail;
	// the service must fail loudly at start instead.
	if opts.LLMEndpoint != "" {
		if u, err := url.Parse(opts.LLMEndpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return DaemonOptions{}, fmt.Errorf("the LLM endpoint must be an http or https URL, but is %q", opts.LLMEndpoint)
		}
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
