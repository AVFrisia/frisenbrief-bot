package convert

import (
	"os/exec"
	"strings"
	"testing"
)

// TestIsImage pins the formats that are deliberately not converted: they
// are only archived as originals instead of logging a conversion failure.
func TestIsImage(t *testing.T) {
	for _, ext := range []string{
		"jpg", "jpeg", "png", "gif", "bmp", "tif", "tiff",
		"webp", "heic", "heif", "avif", "svg",
	} {
		for _, form := range []string{ext, "." + ext, strings.ToUpper(ext), "." + strings.ToUpper(ext)} {
			if !IsImage(form) {
				t.Errorf("IsImage(%q) = false, want true", form)
			}
		}
	}
	for _, ext := range []string{"", "tex", "txt", "pdf", "doc", "docx", "odt", "rtf"} {
		if IsImage(ext) {
			t.Errorf("IsImage(%q) = true, want false", ext)
		}
	}
}

// TestNormalizeBullets rewrites the bullet glyphs plain-text extractors
// emit into "-" list items padded with the blank lines a Markdown list
// needs; every other line, and a bullet character inside a line, passes
// through unchanged.
func TestNormalizeBullets(t *testing.T) {
	cases := []struct{ in, want string }{
		{"• Punkt\n", "- Punkt\n"},
		{"  · eingerückt\n", "  - eingerückt\n"},
		{"‣Punkt ohne Leerzeichen\n", "- Punkt ohne Leerzeichen\n"},
		{"◦ erster\n● zweiter\n", "- erster\n- zweiter\n"},
		{"Termine\n• a\n• b\nDanke\n", "Termine\n\n- a\n- b\n\nDanke\n"},
		{"• a\n\n• b\n", "- a\n\n- b\n"},
		{"Normaler Text\n", "Normaler Text\n"},
		{"Mittelpunkt mitten im Satz · bleibt\n", "Mittelpunkt mitten im Satz · bleibt\n"},
		{"\n", "\n"},
	}
	for _, c := range cases {
		if got := normalizeBullets(c.in); got != c.want {
			t.Errorf("normalizeBullets(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestReflow exercises the pandoc route for plain-text extractor
// output: hard-wrapped lines join into re-wrapped paragraphs, and text
// that looks like markup stays literal.
func TestReflow(t *testing.T) {
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}
	got, err := reflow([]byte("Erste Zeile\nzweite Zeile.\n\nAbsatz_mit_Unterstrich. Und ein <br> Tag.\n"))
	if err != nil {
		t.Fatalf("reflow failed: %v", err)
	}
	if !strings.Contains(got, "Erste Zeile zweite Zeile.") {
		t.Errorf("hard-wrapped lines did not join: %q", got)
	}
	if !strings.Contains(got, `Absatz\_mit\_Unterstrich.`) {
		t.Errorf("intraword underscores were not kept literal: %q", got)
	}
	if !strings.Contains(got, `\textless br\textgreater{}`) {
		t.Errorf("raw HTML was not kept literal: %q", got)
	}
}

// TestFromTxtReflows exercises the .txt route end to end: the decoded
// text goes through pandoc's Markdown reader, so Windows-1252 umlauts
// survive into the LaTeX as UTF-8 and wrapped lines are reflowed.
func TestFromTxtReflows(t *testing.T) {
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}
	// "Erste Zeile\r\nzweite Zeile.\r\n\r\nViele Grüße\r\n" in
	// Windows-1252: the ü is 0xFC, the ß is 0xDF.
	content := "Erste Zeile\r\nzweite Zeile.\r\n\r\nViele Gr\xfc\xdf" + "e\r\n"
	got, err := From("txt", []byte(content))
	if err != nil {
		t.Fatalf("From(txt) failed: %v", err)
	}
	if !strings.Contains(got, "Erste Zeile zweite Zeile.") {
		t.Errorf("hard-wrapped lines did not join: %q", got)
	}
	if !strings.Contains(got, "Viele Grüße") {
		t.Errorf("the Windows-1252 umlauts did not survive: %q", got)
	}
	if strings.Contains(got, "\\glqq") || strings.Contains(got, "\\\"") {
		t.Errorf("the text was LaTeX-escaped instead of reflowed: %q", got)
	}
}
