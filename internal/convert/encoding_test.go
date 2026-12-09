package convert

import "testing"

func TestDecode(t *testing.T) {
	// chardet reliably recognizes valid UTF-8 text.
	if got := decode([]byte("Überraschung")); got != "Überraschung" {
		t.Errorf("decode(utf8) = %q, want %q", got, "Überraschung")
	}
}

func TestDecodeAs(t *testing.T) {
	tests := []struct {
		name    string
		charset string
		content []byte
		want    string
	}{
		{"windows1252", "windows-1252", []byte{0xDC, 0x62, 0x65, 0x72}, "Über"},
		{"latin1 reported as windows1252", "ISO-8859-1", []byte("f\xfc"), "fü"},
		{"unknown charset falls back to utf8", "made-up-charset", []byte{0xC3, 0x28}, "\ufffd("},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decodeAs(tt.content, tt.charset); got != tt.want {
				t.Errorf("decodeAs(%q) = %q, want %q", tt.charset, got, tt.want)
			}
		})
	}
}
