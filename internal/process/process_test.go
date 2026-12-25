package process

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
)

// TestConvert checks the in-memory core the daemon runs on: txt is
// escaped, .tex passes through unchanged and images are skipped.
func TestConvert(t *testing.T) {
	msg := &fetch.Message{
		Subject: "Wattbericht",
		Sender:  "Erika Musterfrau",
		Attachments: []fetch.Attachment{
			{Filename: "notizen.txt", Content: []byte("Hällö mit Ümläuten & 100% schön")},
			{Filename: "foto.jpg", Content: []byte("kein echtes jpeg")},
			{Filename: "fertig.tex", Content: []byte("\\section{Fertig}")},
		},
	}
	files := Convert(msg)
	if len(files) != 2 {
		t.Fatalf("got %d files (%v), want 2 (image skipped)", len(files), files)
	}
	if files[0].Name != "notizen.tex" || files[1].Name != "fertig.tex" {
		t.Errorf("names = %q, %q, want notizen.tex, fertig.tex", files[0].Name, files[1].Name)
	}
	if !bytes.HasPrefix(files[0].Content, []byte("% Von: Erika Musterfrau\r\n% Betreff: Wattbericht\r\n")) {
		t.Errorf("metadata header missing: %q", files[0].Content[:60])
	}
	if !strings.Contains(string(files[0].Content), `H\"all\"o`) {
		t.Errorf("txt was not escaped: %q", files[0].Content)
	}
	if string(files[1].Content) != "% Von: Erika Musterfrau\r\n% Betreff: Wattbericht\r\n\\section{Fertig}" {
		t.Errorf(".tex passthrough broken: %q", files[1].Content)
	}
}

// TestConvertDocx exercises the pandoc route with a real .docx: pandoc's
// markup must survive unescaped — the old code ran pandoc's LaTeX output
// through the plain-text escaper, mangling \textbf into
// \textbackslash{}textbf.
func TestConvertDocx(t *testing.T) {
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}

	// Build a real .docx with pandoc from a small markdown article.
	dir := t.TempDir()
	md := filepath.Join(dir, "artikel.md")
	docx := filepath.Join(dir, "artikel.docx")
	if err := os.WriteFile(md, []byte("# Wattwanderung\n\nDer Krabbenbestand **wächst**.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("pandoc", "-o", docx, md).CombinedOutput(); err != nil {
		t.Skipf("pandoc could not build a docx: %v: %s", err, out)
	}
	docxContent, err := os.ReadFile(docx)
	if err != nil {
		t.Fatal(err)
	}

	msg := &fetch.Message{
		Subject:     "Wattbericht",
		Sender:      "Erika Musterfrau",
		Attachments: []fetch.Attachment{{Filename: "artikel.docx", Content: docxContent}},
	}
	files := Convert(msg)
	if len(files) != 1 || files[0].Name != "artikel.tex" {
		t.Fatalf("got %v, want one artikel.tex", files)
	}
	tex := files[0].Content
	if !bytes.HasPrefix(tex, []byte("% Von: Erika Musterfrau\r\n% Betreff: Wattbericht\r\n")) {
		t.Errorf("metadata header missing: %q", tex[:60])
	}
	if !strings.Contains(string(tex), `\textbf{wächst}`) {
		t.Errorf("pandoc markup did not survive: %q", tex)
	}
	if strings.Contains(string(tex), "textbackslash") {
		t.Errorf("pandoc output was escaped as plain text: %q", tex)
	}
}

// TestConvertSkipsImages makes sure common image formats are not decoded:
// no conversion is attempted and no conversion warning is logged.
func TestConvertSkipsImages(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	msg := &fetch.Message{
		Subject:     "Fotos",
		Sender:      "Erika Musterfrau",
		Attachments: []fetch.Attachment{{Filename: "foto.jpeg", Content: []byte("kein echtes jpeg")}},
	}
	files := Convert(msg)
	if len(files) != 0 {
		t.Errorf("got %v, want no converted files", files)
	}
	log := logs.String()
	if strings.Contains(log, "conversion failed") {
		t.Errorf("image was logged as a conversion failure:\n%s", log)
	}
	if !strings.Contains(log, "image skipped") {
		t.Errorf("image skip was not logged:\n%s", log)
	}
}

// TestTouchupReturnsContent checks the temp-file round trip: whatever
// latexindent does, the content that comes back is usable and complete.
func TestTouchupReturnsContent(t *testing.T) {
	latex := []byte("% Von: Erika\r\n\\section{Fertig}\r\n")
	got := Touchup("notizen.tex", latex)
	if len(got) == 0 {
		t.Error("Touchup returned empty content")
	}
	// Without latexindent the input is returned unchanged; with it, at
	// least the first comment line must survive the formatting pass.
	if !bytes.HasPrefix(got, []byte("% Von: Erika")) {
		t.Errorf("metadata comment did not survive: %q", got)
	}
}
