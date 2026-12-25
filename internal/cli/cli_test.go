package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// argsFor builds the argument list most Parse tests start from: host,
// email, password and date are passed as flags so that nothing is
// prompted, with any extra flags appended.
func argsFor(extra ...string) []string {
	args := []string{"--host", "imap.example.org", "--email", "bot@avfrisia.de",
		"--password", "geheim", "--date", "2021-10-01"}
	return append(args, extra...)
}

func TestParseDate(t *testing.T) {
	d, err := parseDate("2021-10-01")
	if err != nil {
		t.Fatalf("parseDate: %v", err)
	}
	if d.Month() != 10 || d.Day() != 1 || d.Year() != 2021 {
		t.Errorf("got %s, want 2021-10-01", d)
	}
	if _, err := parseDate("01-10-2021"); err == nil {
		t.Error("the DD-MM-YYYY order must be rejected")
	}
	if _, err := parseDate("2021-13-32"); err == nil {
		t.Error("nonsense date must be rejected")
	}
}

func TestParsePromptsForMissing(t *testing.T) {
	// A developer's exported IMAP_PASSWORD must not change what is
	// prompted: pin the environment for tests that rely on it being
	// unset.
	t.Setenv(envPassword, "")
	in := strings.NewReader("imap.example.org\nbot@avfrisia.de\ngeheim\n2021-10-01\n")
	opts, err := Parse([]string{}, in, &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Host != "imap.example.org" || opts.Email != "bot@avfrisia.de" || opts.Password != "geheim" {
		t.Errorf("prompts not filled: %+v", opts)
	}
	if opts.SentTo != "" {
		t.Errorf("SentTo = %q, want the empty default (no recipient filter)", opts.SentTo)
	}
	if opts.Output != "output" {
		t.Errorf("Output = %q, want default", opts.Output)
	}
}

func TestParseKeepsProvidedFlags(t *testing.T) {
	args := argsFor("--output", "artikel")
	opts, err := Parse(args, strings.NewReader(""), &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Host != "imap.example.org" || opts.Output != "artikel" || opts.Password != "geheim" {
		t.Errorf("flags not honored: %+v", opts)
	}
}

func TestParsePasswordFromEnvironment(t *testing.T) {
	t.Setenv(envPassword, "aus-der-umgebung")
	out := &strings.Builder{}
	args := []string{"--host", "imap.example.org", "--email", "bot@avfrisia.de", "--date", "2021-10-01"}
	opts, err := Parse(args, strings.NewReader(""), out)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Password != "aus-der-umgebung" {
		t.Errorf("Password = %q, want the env value", opts.Password)
	}
	if strings.Contains(out.String(), "Password") {
		t.Errorf("password prompt shown despite env var: %q", out.String())
	}

	// An explicit flag wins over the environment.
	args = append(args, "--password", "from-flag")
	opts, err = Parse(args, strings.NewReader(""), out)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Password != "from-flag" {
		t.Errorf("Password = %q, want the flag to win over the env", opts.Password)
	}
}

func TestParseVersion(t *testing.T) {
	_, err := Parse([]string{"--version"}, strings.NewReader(""), &strings.Builder{})
	if !errors.Is(err, ErrVersion) {
		t.Errorf("err = %v, want ErrVersion", err)
	}
}

// TestSplit answers the dispatch rules: "run" (or nothing, or a flag)
// selects the one-off pipeline, "daemon" the service, anything else is
// rejected instead of being silently ignored.
func TestSplit(t *testing.T) {
	tests := []struct {
		args []string
		want string
		rest []string
	}{
		{args: nil, want: CommandRun, rest: nil},
		{args: []string{"--host", "imap.example.org"}, want: CommandRun, rest: []string{"--host", "imap.example.org"}},
		{args: []string{"run", "--host", "imap.example.org"}, want: CommandRun, rest: []string{"--host", "imap.example.org"}},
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
	if _, _, err := Split([]string{"daemn"}); err == nil {
		t.Error("unknown subcommand was accepted")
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

// TestParseDaemonRejectsVerbose guards the removal: the daemon logs on
// Info by default, so --verbose was a silent no-op and is gone.
func TestParseDaemonRejectsVerbose(t *testing.T) {
	if _, err := ParseDaemon(daemonArgs("--verbose"), &strings.Builder{}); err == nil {
		t.Error("--verbose was accepted by the daemon")
	}
}

// TestParseDaemonPasswordFromEnvironment mirrors the one-off rule: the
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

// TestParseDaemonVersion keeps --version working per subcommand.
func TestParseDaemonVersion(t *testing.T) {
	_, err := ParseDaemon([]string{"--version"}, &strings.Builder{})
	if !errors.Is(err, ErrVersion) {
		t.Errorf("err = %v, want ErrVersion", err)
	}
}

func TestParseDebugFlag(t *testing.T) {
	args := argsFor("--debug", "--all")
	opts, err := Parse(args, strings.NewReader(""), &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !opts.Debug || !opts.All {
		t.Errorf("--debug/--all not honored: %+v", opts)
	}
}

func TestParseVerboseFlag(t *testing.T) {
	args := argsFor("--verbose")
	opts, err := Parse(args, strings.NewReader(""), &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !opts.Verbose {
		t.Errorf("--verbose not honored: %+v", opts)
	}

	// Without the flag it stays off: the default output is the spinner.
	opts, err = Parse(argsFor(), strings.NewReader(""), &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Verbose {
		t.Errorf("Verbose set without --verbose: %+v", opts)
	}
}

// openPTYPair returns a connected pseudo-terminal pair so tests can drive
// Parse through a real terminal, exercising the no-echo password path.
func openPTYPair(t *testing.T) (master, slave *os.File) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("pty-based test only runs on Linux")
	}
	// The master is opened non-blocking so os.NewFile registers it with
	// the runtime poller and read deadlines work on it; the slave stays
	// in blocking mode like a regular terminal.
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("open /dev/ptmx: %v", err)
	}
	master = os.NewFile(uintptr(fd), "/dev/ptmx")
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		t.Skipf("TIOCGPTN: %v", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		t.Skipf("TIOCSPTLCK: %v", err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		t.Skipf("open pty slave: %v", err)
	}
	return master, slave
}

// TestParseHidesPasswordOnTerminal answers the interactive prompts through
// a real pty and asserts the password never comes back from the terminal:
// echoing of typed input is the kernel's job, so if the password shows up
// on the master side, echoing was not disabled while it was read.
func TestParseHidesPasswordOnTerminal(t *testing.T) {
	master, slave := openPTYPair(t)
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})

	type result struct {
		opts Options
		err  error
	}
	res := make(chan result, 1)
	go func() {
		opts, err := Parse(nil, slave, slave)
		res <- result{opts, err}
	}()

	var seen strings.Builder // everything sent back over the terminal
	readUntil := func(want string) {
		t.Helper()
		if err := master.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		buf := make([]byte, 256)
		for !strings.Contains(seen.String(), want) {
			n, err := master.Read(buf)
			if n > 0 {
				seen.Write(buf[:n])
			}
			if err != nil {
				t.Fatalf("timed out waiting for %q; got so far: %q", want, seen.String())
			}
		}
	}
	write := func(s string) {
		t.Helper()
		if _, err := master.WriteString(s); err != nil {
			t.Fatalf("write to pty: %v", err)
		}
	}

	write("imap.example.org\n")
	readUntil("Email: ")
	write("bot@avfrisia.de\n")
	readUntil("Password: ")

	// Only send the password once the prompt has actually turned echoing
	// off; earlier the terminal itself would echo what we type.
	deadline := time.Now().Add(5 * time.Second)
	for {
		termios, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
		if err == nil && termios.Lflag&unix.ECHO == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("echo not disabled for password prompt; got so far: %q", seen.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	write("geheim\n")
	readUntil("Since date")
	write("2021-10-01\n")

	select {
	case r := <-res:
		if r.err != nil {
			t.Fatalf("Parse: %v", r.err)
		}
		if r.opts.Password != "geheim" {
			t.Errorf("Password = %q, want %q", r.opts.Password, "geheim")
		}
		if r.opts.Host != "imap.example.org" || r.opts.Email != "bot@avfrisia.de" {
			t.Errorf("prompts not filled: %+v", r.opts)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Parse did not finish; got so far: %q", seen.String())
	}

	// Drain what is still in flight, then check nothing echoed the secret.
	if err := master.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, 256)
	for {
		n, err := master.Read(buf)
		if n > 0 {
			seen.Write(buf[:n])
		}
		if err != nil {
			break
		}
	}
	if out := seen.String(); strings.Contains(out, "geheim") {
		t.Errorf("password was echoed on the terminal: %q", out)
	}
}
