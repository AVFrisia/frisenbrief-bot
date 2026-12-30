package cli

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestSplit answers the dispatch rules: the daemon runs with no
// subcommand, with only flags or with the explicit "daemon" word;
// anything else is rejected instead of being silently ignored.
func TestSplit(t *testing.T) {
	tests := []struct {
		args []string
		want string
		rest []string
	}{
		{args: nil, want: CommandDaemon, rest: nil},
		{args: []string{"--host", "imap.example.org"}, want: CommandDaemon, rest: []string{"--host", "imap.example.org"}},
		{args: []string{"daemon", "--host", "imap.example.org"}, want: CommandDaemon, rest: []string{"--host", "imap.example.org"}},
		{args: []string{"daemon"}, want: CommandDaemon, rest: nil},
	}
	for _, tt := range tests {
		got, rest, err := Split(tt.args)
		if err != nil {
			t.Fatalf("Split(%v): %v", tt.args, err)
		}
		if got != tt.want {
			t.Errorf("Split(%v) = %q, want %q", tt.args, got, tt.want)
		}
		if strings.Join(rest, " ") != strings.Join(tt.rest, " ") {
			t.Errorf("Split(%v) rest = %v, want %v", tt.args, rest, tt.rest)
		}
	}
	for _, unknown := range [][]string{{"daemn"}, {"run", "--host", "imap.example.org"}} {
		if _, _, err := Split(unknown); err == nil {
			t.Errorf("unknown subcommand %v was accepted", unknown)
		}
	}
}

// daemonArgs builds the argument list most ParseDaemon tests start from:
// everything required is passed, so only defaults and extra flags vary.
func daemonArgs(extra ...string) []string {
	args := []string{"--host", "imap.example.org", "--email", "bot@avfrisia.de", "--password", "geheim"}
	return append(args, extra...)
}

// TestParseDaemonDefaults checks the flag defaults of the service mode.
func TestParseDaemonDefaults(t *testing.T) {
	opts, err := ParseDaemon(daemonArgs(), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.SentTo != "" {
		t.Errorf("SentTo = %q, want the empty default (every mail is processed)", opts.SentTo)
	}
	if opts.Recipient != "" {
		t.Errorf("Recipient = %q, want the empty default (target from each mail's recipient headers)", opts.Recipient)
	}
	if opts.Name != "" {
		t.Errorf("Name = %q, want the empty default (only the address)", opts.Name)
	}
	if len(opts.Folders) != 1 || opts.Folders[0] != "INBOX" {
		t.Errorf("Folders = %v, want [INBOX]", opts.Folders)
	}
	if opts.Interval != 5*time.Minute {
		t.Errorf("Interval = %s, want 5m", opts.Interval)
	}
	if opts.SMTPPort != 587 {
		t.Errorf("SMTPPort = %d, want 587", opts.SMTPPort)
	}
	if opts.StatePath != "frisenbrief-bot.state.json" {
		t.Errorf("StatePath = %q, want the default file name", opts.StatePath)
	}
}

// TestParseDaemonBodyMinWords checks the body threshold flag: the body
// pass is on at 100 words by default, 0 disables it and a negative
// value is a typo that must fail loudly.
func TestParseDaemonBodyMinWords(t *testing.T) {
	opts, err := ParseDaemon(daemonArgs(), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.BodyMinWords != 100 {
		t.Errorf("BodyMinWords = %d, want the default 100", opts.BodyMinWords)
	}

	opts, err = ParseDaemon(daemonArgs("--body-min-words", "150"), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.BodyMinWords != 150 {
		t.Errorf("BodyMinWords = %d, want 150", opts.BodyMinWords)
	}

	opts, err = ParseDaemon(daemonArgs("--body-min-words", "0"), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.BodyMinWords != 0 {
		t.Errorf("BodyMinWords = %d, want 0 (body pass disabled)", opts.BodyMinWords)
	}

	if _, err = ParseDaemon(daemonArgs("--body-min-words", "-1"), &strings.Builder{}); err == nil {
		t.Error("a negative --body-min-words was accepted")
	}
}

// TestParseDaemonFlags checks that every flag is honored, including the
// recipient falling back to --sent-to only when unset.
func TestParseDaemonFlags(t *testing.T) {
	opts, err := ParseDaemon(daemonArgs(
		"--name", "Frisenbrief-Bot",
		"--recipient", "redaktion@avfrisia.de",
		"--folders", "INBOX, Frisenbrief ,Archiv,,",
		"--interval", "90s",
		"--smtp-port", "465",
		"--state", "/var/lib/frisenbrief/state.json",
	), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.Name != "Frisenbrief-Bot" {
		t.Errorf("Name = %q, want the flag value", opts.Name)
	}
	if opts.Recipient != "redaktion@avfrisia.de" {
		t.Errorf("Recipient = %q, want the flag value", opts.Recipient)
	}
	want := []string{"INBOX", "Frisenbrief", "Archiv"}
	if strings.Join(opts.Folders, ",") != strings.Join(want, ",") {
		t.Errorf("Folders = %v, want %v (empties dropped, spaces trimmed)", opts.Folders, want)
	}
	if opts.Interval != 90*time.Second {
		t.Errorf("Interval = %s, want 90s", opts.Interval)
	}
	if opts.SMTPPort != 465 {
		t.Errorf("SMTPPort = %d, want 465", opts.SMTPPort)
	}
	if opts.StatePath != "/var/lib/frisenbrief/state.json" {
		t.Errorf("StatePath = %q, want the flag value", opts.StatePath)
	}
}

// TestParseDaemonRejectsMissingValues checks the non-interactive rule: a
// service must not prompt, it fails loudly instead. The environment is
// pinned empty so a developer's exported IMAP_* variables cannot mask
// the missing values.
func TestParseDaemonRejectsMissingValues(t *testing.T) {
	t.Setenv(envHost, "")
	t.Setenv(envEmail, "")
	t.Setenv(envPassword, "")
	for _, args := range [][]string{
		{"--email", "bot@avfrisia.de", "--password", "geheim"},       // no host
		{"--host", "imap.example.org", "--password", "geheim"},       // no email
		{"--host", "imap.example.org", "--email", "bot@avfrisia.de"}, // no password
	} {
		if _, err := ParseDaemon(args, &strings.Builder{}); err == nil {
			t.Errorf("ParseDaemon(%v) succeeded without the required values", args)
		}
	}
}

// TestParseDaemonEnvironment checks the env fallbacks: host, email and
// password all come from the environment file, and an explicit flag wins.
func TestParseDaemonEnvironment(t *testing.T) {
	t.Setenv(envHost, "imap.example.org")
	t.Setenv(envEmail, "bot@avfrisia.de")
	t.Setenv(envPassword, "aus-der-umgebung")

	opts, err := ParseDaemon(nil, &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.Host != "imap.example.org" || opts.Email != "bot@avfrisia.de" || opts.Password != "aus-der-umgebung" {
		t.Errorf("env values not used: %+v", opts)
	}

	// Flags win over the environment.
	opts, err = ParseDaemon(daemonArgs("--host", "flag.example.org"), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.Host != "flag.example.org" {
		t.Errorf("Host = %q, want the flag to win over the env", opts.Host)
	}
}

// TestParseDaemonRejectsBadSMTPPort checks the port sanity check: a
// nonsense port must fail at parse time, not at the first dial.
func TestParseDaemonRejectsBadSMTPPort(t *testing.T) {
	for _, port := range []string{"0", "-1", "70000"} {
		if _, err := ParseDaemon(daemonArgs("--smtp-port", port), &strings.Builder{}); err == nil {
			t.Errorf("--smtp-port %s was accepted", port)
		}
	}
}

// TestParseDaemonRejectsUnknownFlags guards the strictness: the daemon
// has no --verbose (it logs on Info by default) and no leftovers from
// the removed one-off mode, and unknown flags must fail loudly instead
// of being silently ignored.
func TestParseDaemonRejectsUnknownFlags(t *testing.T) {
	for _, flag := range []string{"--verbose", "--output", "--date", "--all"} {
		if _, err := ParseDaemon(daemonArgs(flag), &strings.Builder{}); err == nil {
			t.Errorf("%s was accepted by the daemon", flag)
		}
	}
}

// TestParseDaemonPasswordFromEnvironment checks the password rule: the
// environment fills the password, an explicit flag wins.
func TestParseDaemonPasswordFromEnvironment(t *testing.T) {
	t.Setenv(envPassword, "aus-der-umgebung")
	opts, err := ParseDaemon(
		[]string{"--host", "imap.example.org", "--email", "bot@avfrisia.de"},
		&strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.Password != "aus-der-umgebung" {
		t.Errorf("Password = %q, want the env value", opts.Password)
	}
	opts, err = ParseDaemon(daemonArgs(), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.Password != "geheim" {
		t.Errorf("Password = %q, want the flag to win over the env", opts.Password)
	}
}

// TestParseDaemonIntervalValidation rejects a zero or negative interval:
// without IDLE push the daemon would otherwise never look again.
func TestParseDaemonIntervalValidation(t *testing.T) {
	if _, err := ParseDaemon(daemonArgs("--interval", "0"), &strings.Builder{}); err == nil {
		t.Error("zero interval was accepted")
	}
	if _, err := ParseDaemon(daemonArgs("--interval", "-5m"), &strings.Builder{}); err == nil {
		t.Error("negative interval was accepted")
	}
}

// TestParseDaemonRejectsBadLLMEndpoint checks the endpoint sanity check:
// a scheme-less or hostless URL would only fail at the first incoming
// mail, and the service must fail loudly at start instead.
func TestParseDaemonRejectsBadLLMEndpoint(t *testing.T) {
	t.Setenv(envLLMEndpoint, "")
	for _, endpoint := range []string{"localhost:11434/v1", "ftp://llm.example.org", "https://", "https:///v1"} {
		if _, err := ParseDaemon(daemonArgs("--llm-endpoint", endpoint, "--llm-model", "m"), &strings.Builder{}); err == nil {
			t.Errorf("LLM endpoint %q was accepted", endpoint)
		}
	}
	opts, err := ParseDaemon(daemonArgs("--llm-endpoint", "http://localhost:11434/v1", "--llm-model", "m"), &strings.Builder{})
	if err != nil {
		t.Errorf("ParseDaemon rejected a plain-http endpoint: %v", err)
	}
	if opts.LLMEndpoint != "http://localhost:11434/v1" {
		t.Errorf("LLMEndpoint = %q, want the flag value", opts.LLMEndpoint)
	}
}

// TestParseDaemonVersion keeps --version working.
func TestParseDaemonVersion(t *testing.T) {
	_, err := ParseDaemon([]string{"--version"}, &strings.Builder{})
	if !errors.Is(err, ErrVersion) {
		t.Errorf("err = %v, want ErrVersion", err)
	}
}

// TestParseDaemonLLMEnvironment checks the LLM env fallbacks: endpoint,
// model, key, prompt and the tuning knobs all come from the environment,
// and a flag wins.
func TestParseDaemonLLMEnvironment(t *testing.T) {
	t.Setenv(envLLMEndpoint, "https://llm.example.org/v1")
	t.Setenv(envLLMModel, "test-model")
	t.Setenv(envLLMAPIKey, "aus-der-umgebung")
	t.Setenv(envLLMPrompt, "Korrigiere den Text.")
	t.Setenv(envLLMReasoningEffort, "low")
	t.Setenv(envLLMMaxTokens, "4096")

	opts, err := ParseDaemon(daemonArgs(), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.LLMEndpoint != "https://llm.example.org/v1" || opts.LLMModel != "test-model" ||
		opts.LLMAPIKey != "aus-der-umgebung" || opts.LLMPrompt != "Korrigiere den Text." ||
		opts.LLMReasoningEffort != "low" || opts.LLMMaxTokens != 4096 {
		t.Errorf("LLM env values not used: %+v", opts)
	}

	// Flags win over the environment.
	opts, err = ParseDaemon(daemonArgs("--llm-endpoint", "https://flag.example.org/v1", "--llm-max-tokens", "2048"), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.LLMEndpoint != "https://flag.example.org/v1" {
		t.Errorf("LLMEndpoint = %q, want the flag to win over the env", opts.LLMEndpoint)
	}
	if opts.LLMMaxTokens != 2048 {
		t.Errorf("LLMMaxTokens = %d, want the flag to win over the env", opts.LLMMaxTokens)
	}

	// An explicitly passed zero cap means "server default" and beats the
	// environment like any other flag value.
	opts, err = ParseDaemon(daemonArgs("--llm-max-tokens", "0"), &strings.Builder{})
	if err != nil {
		t.Fatalf("ParseDaemon: %v", err)
	}
	if opts.LLMMaxTokens != 0 {
		t.Errorf("LLMMaxTokens = %d, want the explicit zero to win over the env", opts.LLMMaxTokens)
	}
}

// TestParseDaemonRejectsBadLLMTuning checks the tuning knobs: a negative
// token cap is a typo, and a non-numeric LLM_MAX_TOKENS must fail
// loudly instead of being ignored.
func TestParseDaemonRejectsBadLLMTuning(t *testing.T) {
	if _, err := ParseDaemon(daemonArgs("--llm-max-tokens", "-5"), &strings.Builder{}); err == nil {
		t.Error("a negative --llm-max-tokens was accepted")
	}
	t.Setenv(envLLMMaxTokens, "viele")
	if _, err := ParseDaemon(daemonArgs(), &strings.Builder{}); err == nil || !strings.Contains(err.Error(), envLLMMaxTokens) {
		t.Errorf("ParseDaemon with a non-numeric %s = %v, want an error naming it", envLLMMaxTokens, err)
	}
}

// TestParseDaemonLLMNeedsEndpointAndModel checks the pair rule: the pass
// is off when neither is set, and one without the other is an error.
func TestParseDaemonLLMNeedsEndpointAndModel(t *testing.T) {
	t.Setenv(envLLMEndpoint, "")
	t.Setenv(envLLMModel, "")

	if _, err := ParseDaemon(daemonArgs(), &strings.Builder{}); err != nil {
		t.Errorf("ParseDaemon without LLM flags failed: %v", err)
	}
	if _, err := ParseDaemon(daemonArgs("--llm-endpoint", "https://llm.example.org/v1", "--llm-model", "m"), &strings.Builder{}); err != nil {
		t.Errorf("ParseDaemon with both LLM flags failed: %v", err)
	}
	if _, err := ParseDaemon(daemonArgs("--llm-endpoint", "https://llm.example.org/v1"), &strings.Builder{}); err == nil {
		t.Error("--llm-endpoint without --llm-model was accepted")
	}
	if _, err := ParseDaemon(daemonArgs("--llm-model", "m"), &strings.Builder{}); err == nil {
		t.Error("--llm-model without --llm-endpoint was accepted")
	}
}
