// Package touchup runs the final formatting pass on generated LaTeX files.
package touchup

import (
	"log/slog"
	"os/exec"
	"sync"
)

// latexindentPath resolves latexindent once per run; the lookup result is
// reused for every file.
var latexindentPath = sync.OnceValues(func() (string, error) {
	return exec.LookPath("latexindent")
})

// File runs latexindent on path, replacing it in place. A missing or
// failing latexindent is logged instead of aborting: the unformatted file
// is still usable.
func File(path string) {
	bin, err := latexindentPath()
	if err != nil {
		slog.Warn("latexindent nicht gefunden, überspringe Formatierung", "datei", path)
		return
	}
	cmd := exec.Command(bin, path, "-s", "-m", "-o", path)
	if err := cmd.Run(); err != nil {
		slog.Warn("latexindent fehlgeschlagen", "datei", path, "fehler", err)
	}
}
