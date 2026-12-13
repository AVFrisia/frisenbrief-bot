package fetch

import (
	"bytes"
	"strings"
	"testing"
)

// TestMaskingWriterMasksLogin makes sure the password never reaches the
// output, even when the LOGIN line arrives split across two writes.
func TestMaskingWriterMasksLogin(t *testing.T) {
	var buf bytes.Buffer
	w := maskingWriter{w: &buf}
	for _, chunk := range []string{"a001 LOGIN benutzer sekret", "\r\na002 OK fertig\r\n"} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	out := buf.String()
	if strings.Contains(out, "sekret") {
		t.Errorf("password leaked into the debug log: %q", out)
	}
	if !strings.Contains(out, "LOGIN [geheim]") {
		t.Errorf("LOGIN line not masked: %q", out)
	}
	if !strings.Contains(out, "a002 OK fertig") {
		t.Errorf("other lines mangled: %q", out)
	}
}

// TestMaskingWriterHoldsBackPartialLines pins the buffering: a write
// without a trailing newline is not forwarded until the line completes.
func TestMaskingWriterHoldsBackPartialLines(t *testing.T) {
	var buf bytes.Buffer
	w := maskingWriter{w: &buf}
	if _, err := w.Write([]byte("a001 OK halb")); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Errorf("partial line forwarded early: %q", buf.String())
	}
	if _, err := w.Write([]byte("e zeile\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "a001 OK halbe zeile\r\n" {
		t.Errorf("got %q, want the completed line", got)
	}
}
