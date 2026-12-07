package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestParseDatum(t *testing.T) {
	d, err := parseDatum("01-10-2021")
	if err != nil {
		t.Fatalf("parseDatum: %v", err)
	}
	if d.Month() != 10 || d.Day() != 1 || d.Year() != 2021 {
		t.Errorf("got %s, want 01-10-2021", d)
	}
	if _, err := parseDatum("2021-10-01"); err == nil {
		t.Error("ISO order must be rejected")
	}
	if _, err := parseDatum("32-13-2021"); err == nil {
		t.Error("nonsense date must be rejected")
	}
}

func TestParsePromptsForMissing(t *testing.T) {
	in := strings.NewReader("imap.example.org\nbot@avfrisia.de\ngeheim\n01-10-2021\n")
	opts, err := Parse([]string{}, in, &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Host != "imap.example.org" || opts.Email != "bot@avfrisia.de" || opts.Password != "geheim" {
		t.Errorf("prompts not filled: %+v", opts)
	}
	if opts.SentTo != defaultSentTo {
		t.Errorf("SentTo = %q, want default", opts.SentTo)
	}
	if opts.Output != "output" {
		t.Errorf("Output = %q, want default", opts.Output)
	}
}

func TestParseKeepsProvidedFlags(t *testing.T) {
	args := []string{"--host", "imap.example.org", "--email", "bot@avfrisia.de",
		"--passwort", "geheim", "--datum", "01-10-2021", "--output", "artikel"}
	opts, err := Parse(args, strings.NewReader(""), &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Host != "imap.example.org" || opts.Output != "artikel" || opts.Password != "geheim" {
		t.Errorf("flags not honored: %+v", opts)
	}
}

func TestParseVersion(t *testing.T) {
	_, err := Parse([]string{"--version"}, strings.NewReader(""), &strings.Builder{})
	if !errors.Is(err, ErrVersion) {
		t.Errorf("err = %v, want ErrVersion", err)
	}
}

func TestParseDebugFlag(t *testing.T) {
	args := []string{"--debug", "--all", "--host", "imap.example.org", "--email", "bot@avfrisia.de",
		"--passwort", "geheim", "--datum", "01-10-2021"}
	opts, err := Parse(args, strings.NewReader(""), &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !opts.Debug || !opts.All {
		t.Errorf("--debug/--all not honored: %+v", opts)
	}
}
