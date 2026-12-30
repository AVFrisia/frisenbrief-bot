package process

import "testing"

// TestStampPrependsTheNotice checks the notice placement: it goes on
// top of the text, and the daemon attaches the metadata header above it
// afterwards, so the finished file reads Von, Betreff, Processed-by.
func TestStampPrependsTheNotice(t *testing.T) {
	got := string(Stamp([]byte("Körper\r\n"), "test-model"))
	want := "% Processed by test-model\r\nKörper\r\n"
	if got != want {
		t.Errorf("Stamp = %q, want %q", got, want)
	}
}

// TestStampLeavesTheInputUntouched checks that stamping copies instead
// of mutating: the original content is still in use by the caller.
func TestStampLeavesTheInputUntouched(t *testing.T) {
	content := []byte("Körper")
	_ = Stamp(content, "m")
	if string(content) != "Körper" {
		t.Errorf("the input was mutated: %q", content)
	}
}

// TestStampFlattensTheModelName checks that a model identifier cannot
// inject further LaTeX comment lines, like the header values.
func TestStampFlattensTheModelName(t *testing.T) {
	got := string(Stamp([]byte("Körper"), "model\r\ninjected\nline"))
	// flatten maps \r and \n to a space each, so \r\n becomes two.
	if got != "% Processed by model  injected line\r\nKörper" {
		t.Errorf("Stamp = %q, want the flattened notice", got)
	}
}
