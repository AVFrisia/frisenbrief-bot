package ui

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/rivo/uniseg"
)

// newTestSpinner builds a spinner with an injectable terminal state, so
// the rendering paths can be tested without a real terminal.
func newTestSpinner(out io.Writer, tty bool) *Spinner {
	return &Spinner{out: out, tty: tty, width: 80}
}

func TestSpinnerSilentWithoutTerminal(t *testing.T) {
	var buf bytes.Buffer
	s := newTestSpinner(&buf, false)
	s.Start("Lade …")
	s.Setf("Konvertiere %s …", "bericht.docx")
	s.Add(2)
	s.Stop()
	if buf.Len() != 0 {
		t.Errorf("spinner wrote to a non-terminal: %q", buf.String())
	}
}

func TestSpinnerRendersActivity(t *testing.T) {
	var buf bytes.Buffer
	s := newTestSpinner(&buf, true)
	defer s.Stop() // ends the render loop, so it cannot race the asserts
	s.Start("Verbinde …")
	want := erase + "⠋ Verbinde …"
	if got := buf.String(); !strings.Contains(got, want) {
		t.Errorf("Start rendered %q, want it to contain %q", got, want)
	}

	buf.Reset()
	s.Setf("Loading mails from INBOX (%d/%d) …", 3, 25)
	want = erase + "⠋ Loading mails from INBOX (3/25) …"
	if got := buf.String(); !strings.Contains(got, want) {
		t.Errorf("Setf rendered %q, want it to contain %q", got, want)
	}

	buf.Reset()
	s.Add(2)
	want = erase + "⠋ Loading mails from INBOX (3/25) … · 2 done"
	if got := buf.String(); got != want {
		t.Errorf("Add rendered %q, want %q", got, want)
	}
}

func TestSpinnerStopClearsLine(t *testing.T) {
	var buf bytes.Buffer
	s := newTestSpinner(&buf, true)
	s.Start("Lade …")

	buf.Reset()
	s.Stop()
	if got := buf.String(); got != erase {
		t.Errorf("Stop wrote %q, want just the erase sequence %q", got, erase)
	}

	// After Stop the writer passes output through unchanged and nothing
	// redraws the spinner.
	buf.Reset()
	if _, err := s.Writer().Write([]byte("rest\n")); err != nil {
		t.Fatalf("write after Stop: %v", err)
	}
	if got := buf.String(); got != "rest\n" {
		t.Errorf("writer after Stop wrote %q, want %q", got, "rest\n")
	}

	s.Stop() // must not erase a second time or panic
	if buf.Len() != len("rest\n") {
		t.Errorf("second Stop wrote %q", buf.String())
	}
}

func TestWriterPartsTheSpinnerAroundLogLines(t *testing.T) {
	var buf bytes.Buffer
	s := newTestSpinner(&buf, true)
	defer s.Stop() // ends the render loop, so it cannot race the asserts
	s.Start("Konvertiere …")

	buf.Reset()
	w := s.Writer()
	if _, err := w.Write([]byte("zeit=2026-12-13 meldung=\"Konvertiert\" datei=bericht.docx\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	want := erase + "zeit=2026-12-13 meldung=\"Konvertiert\" datei=bericht.docx\n" + erase + "⠋ Konvertiere …"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// A write without trailing newline must not redraw the spinner: the
	// line is still being built.
	buf.Reset()
	if _, err := w.Write([]byte("hallo")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := buf.String(); got != erase+"hallo" {
		t.Errorf("partial write produced %q, want %q", got, erase+"hallo")
	}
}

func TestSpinnerTruncatesToTerminalWidth(t *testing.T) {
	var buf bytes.Buffer
	s := newTestSpinner(&buf, true)
	defer s.Stop() // ends the render loop, so it cannot race the asserts
	s.width = 20
	s.Start("eine sehr lange Betreffzeile die nicht in die Zeile passt")
	got := buf.String()
	if strings.Contains(got, "\n") {
		t.Errorf("status line wrapped: %q", got)
	}
	if !strings.Contains(got, "…") {
		t.Errorf("long status not truncated with ellipsis: %q", got)
	}
	if w := uniseg.StringWidth(strings.TrimPrefix(got, erase)); w > 20 {
		t.Errorf("status line is %d cells wide, want at most 20: %q", w, got)
	}

	// A status that fits is left untouched.
	buf.Reset()
	s.Setf("kurz …")
	if got := buf.String(); !strings.Contains(got, "kurz …") {
		t.Errorf("short status mangled: %q", got)
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		in    string
		cells int
		want  string
	}{
		{"kurz", 10, "kurz"},
		{"exakt10zeichen", 10, "exakt10ze…"},
		{"genau10!", 10, "genau10!"},
		{"zu lang für die Zeile", 10, "zu lang f…"},
		{"", 5, ""},
		{"jede Länge", 0, ""},
		{"日本語のテキスト", 6, "日本…"}, // wide runes count as 2 cells
	}
	for _, tt := range tests {
		if got := truncate(tt.in, tt.cells); got != tt.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.in, tt.cells, got, tt.want)
		}
	}
}

func TestGlobalCallsWithoutSpinnerAreNoOps(t *testing.T) {
	prev := current.Load()
	t.Cleanup(func() { current.Store(prev) })
	current.Store(nil)

	Setf("Konvertiere %s …", "test.docx") // must not panic
	Add(1)                                // must not panic
	if w := Writer(); w != os.Stderr {
		t.Errorf("Writer() = %v, want os.Stderr", w)
	}
}

func TestGlobalCallsReachInstalledSpinner(t *testing.T) {
	prev := current.Load()
	t.Cleanup(func() { current.Store(prev) })

	var buf bytes.Buffer
	s := newTestSpinner(&buf, true)
	defer s.Stop() // ends the render loop, so it cannot race the asserts
	current.Store(s)

	s.Start("Lade …")
	buf.Reset()
	Setf("Konvertiere %s …", "test.docx")
	if got := buf.String(); !strings.Contains(got, "Konvertiere test.docx …") {
		t.Errorf("Setf did not reach the spinner: %q", got)
	}
	buf.Reset()
	Add(3)
	if got := buf.String(); !strings.Contains(got, "· 3 done") {
		t.Errorf("Add did not reach the spinner: %q", got)
	}
	// Writer() must route through the spinner's line-aware writer.
	if _, ok := Writer().(lineWriter); !ok {
		t.Errorf("Writer() = %T, want lineWriter", Writer())
	}
}
