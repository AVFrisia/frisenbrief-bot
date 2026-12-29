package process

import "testing"

// TestStampInsertsUnderTheHeader checks the notice placement: under the
// Von/Betreff comments, before the converted text.
func TestStampInsertsUnderTheHeader(t *testing.T) {
	content := []byte("% Von: Erika Musterfrau\r\n% Betreff: Wattbericht\r\nKörper\r\n")
	got := string(Stamp(content, "test-model"))
	want := "% Von: Erika Musterfrau\r\n% Betreff: Wattbericht\r\n% Processed by test-model\r\nKörper\r\n"
	if got != want {
		t.Errorf("Stamp = %q, want %q", got, want)
	}
}

// TestStampLeavesTheInputUntouched checks that stamping copies instead
// of mutating: the original content is still in use by the caller.
func TestStampLeavesTheInputUntouched(t *testing.T) {
	content := []byte("% Von: a\r\n% Betreff: b\r\nKörper")
	_ = Stamp(content, "m")
	if string(content) != "% Von: a\r\n% Betreff: b\r\nKörper" {
		t.Errorf("the input was mutated: %q", content)
	}
}

// TestStampWithoutHeaderPrepends checks the fallback for content the
// Convert header did not lead: the notice still goes on top.
func TestStampWithoutHeaderPrepends(t *testing.T) {
	got := string(Stamp([]byte("Körper\r\n"), "m"))
	want := "% Processed by m\r\nKörper\r\n"
	if got != want {
		t.Errorf("Stamp = %q, want %q", got, want)
	}
}

// TestStampFlattensTheModelName checks that a model identifier cannot
// inject further LaTeX comment lines, like the header values.
func TestStampFlattensTheModelName(t *testing.T) {
	got := string(Stamp([]byte("% Betreff: b\r\nKörper"), "model\r\ninjected\nline"))
	// flatten maps \r and \n to a space each, so \r\n becomes two.
	if got != "% Betreff: b\r\n% Processed by model  injected line\r\nKörper" {
		t.Errorf("Stamp = %q, want the flattened notice", got)
	}
}
