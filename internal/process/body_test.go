package process

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
)

// TestBodyWords checks the counting rules: the plain part wins over the
// HTML part, HTML markup does not inflate the count and a mail without
// text parts counts zero.
func TestBodyWords(t *testing.T) {
	tests := []struct {
		name string
		msg  *fetch.Message
		want int
	}{
		{
			name: "plain part",
			msg:  &fetch.Message{TextBody: []byte("eins zwei drei\nvier")},
			want: 4,
		},
		{
			name: "plain part wins over HTML",
			msg: &fetch.Message{
				TextBody: []byte("eins zwei"),
				HTMLBody: []byte("<p>eins zwei drei vier fünf</p>"),
			},
			want: 2,
		},
		{
			name: "HTML only, tags stripped",
			msg:  &fetch.Message{HTMLBody: []byte("<p>Ein <b>Absatz</b> mit Worten.</p>\n<div>Noch einer.</div>")},
			want: 6,
		},
		{
			name: "HTML comments do not count",
			msg:  &fetch.Message{HTMLBody: []byte("<!-- Kopfzeile mit Worten -->\n<p>Wort</p>")},
			want: 1,
		},
		{
			name: "no text at all",
			msg: &fetch.Message{
				Attachments: []fetch.Attachment{{Filename: "artikel.docx", Content: []byte("…")}},
			},
			want: 0,
		},
	}
	for _, tt := range tests {
		if got := BodyWords(tt.msg); got != tt.want {
			t.Errorf("%s: BodyWords = %d, want %d", tt.name, got, tt.want)
		}
	}
}

// mustConvertBody converts msg and requires the file named after the
// subject ("Wattbericht.tex"); it returns the converted text.
func mustConvertBody(t *testing.T, msg *fetch.Message) string {
	t.Helper()
	file, ok := ConvertBody(msg)
	if !ok {
		t.Fatal("ConvertBody = false, want a converted file")
	}
	if file.Name != "Wattbericht.tex" {
		t.Errorf("Name = %q, want Wattbericht.tex", file.Name)
	}
	return string(file.Content)
}

// TestConvertBodyPlain checks the always-available route: a plain body
// becomes a .tex named after the subject. With pandoc the text reflows
// through the Markdown reader and ships as UTF-8; without it, the
// escape-only fallback keeps the text usable.
func TestConvertBodyPlain(t *testing.T) {
	msg := &fetch.Message{
		Subject:  "Wattbericht",
		TextBody: []byte("Hällö, watt für ein Tag."),
	}
	tex := mustConvertBody(t, msg)
	if _, err := exec.LookPath("pandoc"); err == nil {
		if !strings.Contains(tex, "Hällö, watt für ein Tag.") {
			t.Errorf("the reflowed body did not keep the text: %q", tex)
		}
		return
	}
	if want := "H\\\"all\\\"o, watt f\\\"ur ein Tag."; tex != want {
		t.Errorf("Content = %q, want %q", tex, want)
	}
}

// TestConvertBodyHTML exercises the preferred route: HTML goes through
// pandoc, whose output must stay unescaped LaTeX — like the pandoc
// attachment route.
func TestConvertBodyHTML(t *testing.T) {
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}
	msg := &fetch.Message{
		Subject:  "Wattbericht",
		HTMLBody: []byte("<p>Ein <b>Absatz</b> mit Wattwanderung.</p>"),
	}
	tex := mustConvertBody(t, msg)
	if !strings.Contains(tex, `\textbf{Absatz}`) {
		t.Errorf("HTML markup did not survive: %q", tex)
	}
	if strings.Contains(tex, `textbackslash`) {
		t.Errorf("pandoc output was escaped as plain text: %q", tex)
	}
}

// TestConvertBodyWithoutText checks the refusal: a mail without text
// parts yields no file.
func TestConvertBodyWithoutText(t *testing.T) {
	msg := &fetch.Message{Subject: "Wattbericht"}
	if _, ok := ConvertBody(msg); ok {
		t.Error("ConvertBody = true, want false without a text part")
	}
}

// TestConvertBodyHostileSubject checks that a subject cannot smuggle
// path separators into the file names.
func TestConvertBodyHostileSubject(t *testing.T) {
	msg := &fetch.Message{
		Subject:  "../../etc/passwd",
		TextBody: []byte("Wort"),
	}
	file, ok := ConvertBody(msg)
	if !ok {
		t.Fatal("ConvertBody = false, want a converted file")
	}
	if strings.Contains(file.Name, "/") {
		t.Errorf("Name = %q, want a flat file name", file.Name)
	}
}

// TestOriginalBody checks the original that travels with the reply: the
// HTML part as <Subject>.html when present, the plain part as
// <Subject>.txt otherwise, nothing when there is no text.
func TestOriginalBody(t *testing.T) {
	msg := &fetch.Message{
		Subject:  "Wattbericht",
		HTMLBody: []byte("<p>HTML</p>"),
		TextBody: []byte("Plain"),
	}
	name, content, ok := OriginalBody(msg)
	if !ok || name != "Wattbericht.html" || string(content) != "<p>HTML</p>" {
		t.Errorf("OriginalBody = (%q, %q, %v), want the HTML part", name, content, ok)
	}

	msg.HTMLBody = nil
	name, content, ok = OriginalBody(msg)
	if !ok || name != "Wattbericht.txt" || string(content) != "Plain" {
		t.Errorf("OriginalBody = (%q, %q, %v), want the plain part", name, content, ok)
	}

	if _, _, ok := OriginalBody(&fetch.Message{}); ok {
		t.Error("OriginalBody = ok without a text part, want false")
	}
}
