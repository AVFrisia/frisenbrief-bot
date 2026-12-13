package process

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeFilename(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"bericht.docx", "bericht.docx"},
		{"Öl und Essig.tex", "Öl und Essig.tex"},
		{"pfad/angriff.docx", "pfad_angriff.docx"},
		{"back\\slash.pdf", "back_slash.pdf"},
		{"steuer\x00zeichen\x07", "steuer_zeichen_"},
		{"  eingerückt  ", "eingerückt"},
		{"abschließender punkt.", "abschließender punkt"},
		{".", "unbenannt"},
		{"..", "unbenannt"},
		{"", "unbenannt"},
		{"///", "_"},
	}
	for _, tt := range tests {
		if got := sanitizeFilename(tt.in); got != tt.want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSanitizeFilenameTruncatesTo255Bytes(t *testing.T) {
	// 130 umlauts are 260 bytes; truncation must not split a rune.
	name := strings.Repeat("ä", 130)
	got := sanitizeFilename(name)
	if len(got) > 255 {
		t.Fatalf("len = %d, want <= 255", len(got))
	}
	if utf8.RuneCountInString(got) != 127 {
		t.Fatalf("runes = %d, want 127", utf8.RuneCountInString(got))
	}
}

func TestSanitizeFilenameKeepsExtensionWhenTruncating(t *testing.T) {
	// A name that hits the 255-byte limit must keep its extension, so
	// the converter still recognizes the file type.
	name := strings.Repeat("x", 300) + ".txt"
	got := sanitizeFilename(name)
	if len(got) != 255 {
		t.Errorf("len = %d, want 255", len(got))
	}
	if !strings.HasSuffix(got, ".txt") {
		t.Errorf("extension lost in truncation: %q", got)
	}

	// Without a (plausible) extension, plain truncation applies.
	if got := sanitizeFilename(strings.Repeat("x", 300) + ".unrealistischlang"); got == "" || len(got) > 255 {
		t.Errorf("long extension not handled: %q", got)
	}
}

func TestTexName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"bericht.docx", "bericht.tex"},
		{"bericht", "bericht.tex"},
		{"bericht.sonder.zeichen.pdf", "bericht.sonder.zeichen.tex"},
	}
	for _, tt := range tests {
		if got := texName(tt.in); got != tt.want {
			t.Errorf("texName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
