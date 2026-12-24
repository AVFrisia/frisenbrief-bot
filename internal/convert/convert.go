// Package convert turns attachment bytes into LaTeX source.
package convert

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// warningHeader is prepended to files whose formatting could not be
// preserved, so editors know to check the original.
const warningHeader = "% Achtung: Formatierung war nicht möglich.\r\n"

// imageExtensions are the common image formats. Images cannot sensibly
// become LaTeX text: they are never decoded, only archived as originals.
var imageExtensions = map[string]bool{
	"avif": true,
	"bmp":  true,
	"gif":  true,
	"heic": true,
	"heif": true,
	"jpeg": true,
	"jpg":  true,
	"png":  true,
	"svg":  true,
	"tif":  true,
	"tiff": true,
	"webp": true,
}

// IsImage reports whether ext is a common image format that From does not
// convert. The extension is matched case-insensitively, with or without
// the leading dot.
func IsImage(ext string) bool {
	return imageExtensions[strings.ToLower(strings.TrimPrefix(ext, "."))]
}

// From converts content with the given file extension to LaTeX source.
// The extension is matched case-insensitively without the leading dot.
// Common image formats are not converted; callers can detect them with
// IsImage and skip them instead.
func From(ext string, content []byte) (string, error) {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	switch ext {
	case "":
		return "", fmt.Errorf("Anhang hat keine Dateiendung")
	case "tex":
		// Already LaTeX: pass it through unchanged.
		return string(content), nil
	case "txt":
		return text(content), nil
	case "pdf":
		return fallback("pdftotext", content, "-enc", "UTF-8")
	case "doc":
		return fallback("antiword", content, "-m", "UTF-8.txt")
	}
	formats, err := pandocInputFormats()
	if err != nil {
		return "", fmt.Errorf("pandoc ist nicht verfügbar: %w", err)
	}
	if !formats[ext] {
		return "", fmt.Errorf("kein Konverter für .%s", ext)
	}
	// Pandoc already produces LaTeX; its output must not be escaped again.
	return runConverter("pandoc", content, "-f", ext, "-t", "latex")
}

// runConverter runs a command-line converter on content, passing the
// content as a temporary file and returning its stdout unchanged.
func runConverter(command string, content []byte, args ...string) (string, error) {
	out, err := withTempFile(content, func(path string) (string, error) {
		return run(exec.Command(command, append(args, path)...))
	})
	if err != nil {
		return "", fmt.Errorf("%s fehlgeschlagen: %w", command, err)
	}
	return out, nil
}

// fallback converts with a plain-text extractor. Its output is LaTeX-
// escaped and marked as having lost its formatting.
func fallback(command string, content []byte, args ...string) (string, error) {
	out, err := runConverter(command, content, args...)
	if err != nil {
		return "", err
	}
	return warningHeader + text([]byte(out)), nil
}

// pandocInputFormats returns the input formats this pandoc supports,
// queried once. Mirror of the old bot's pypandoc.get_pandoc_formats().
var pandocInputFormats = sync.OnceValues(func() (map[string]bool, error) {
	out, err := run(exec.Command("pandoc", "--list-input-formats"))
	if err != nil {
		return nil, err
	}
	formats := make(map[string]bool)
	for _, line := range strings.Fields(string(out)) {
		formats[strings.ToLower(line)] = true
	}
	return formats, nil
})

// withTempFile writes content to a temporary file, calls fn with its path
// and removes the file afterwards.
func withTempFile(content []byte, fn func(path string) (string, error)) (string, error) {
	f, err := os.CreateTemp("", "frisenbrief-*")
	if err != nil {
		return "", err
	}
	// The temp file is best-effort cleanup; the conversion result does
	// not depend on it.
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return fn(f.Name())
}

// run runs cmd and returns its stdout; on failure the command's stderr is
// included in the error.
func run(cmd *exec.Cmd) (string, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return string(out), nil
}
