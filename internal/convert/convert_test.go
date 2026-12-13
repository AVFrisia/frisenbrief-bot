package convert

import (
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
