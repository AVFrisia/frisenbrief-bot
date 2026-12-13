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

func TestParsePasswordFromEnvironment(t *testing.T) {
	t.Setenv(envPassword, "aus-der-umgebung")
	out := &strings.Builder{}
	args := []string{"--host", "imap.example.org", "--email", "bot@avfrisia.de", "--datum", "01-10-2021"}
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
	args = append(args, "--passwort", "vom-flag")
	opts, err = Parse(args, strings.NewReader(""), out)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if opts.Password != "vom-flag" {
		t.Errorf("Password = %q, want the flag to win over the env", opts.Password)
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

func TestParseVerboseFlag(t *testing.T) {
	args := []string{"--verbose", "--host", "imap.example.org", "--email", "bot@avfrisia.de",
		"--passwort", "geheim", "--datum", "01-10-2021"}
	opts, err := Parse(args, strings.NewReader(""), &strings.Builder{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !opts.Verbose {
		t.Errorf("--verbose not honored: %+v", opts)
	}

	// Without the flag it stays off: the default output is the spinner.
	opts, err = Parse([]string{"--host", "imap.example.org", "--email", "bot@avfrisia.de",
		"--passwort", "geheim", "--datum", "01-10-2021"}, strings.NewReader(""), &strings.Builder{})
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
	readUntil("E-Mail: ")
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
	readUntil("Ab Datum")
	write("01-10-2021\n")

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
