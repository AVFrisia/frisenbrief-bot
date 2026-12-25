// Package process turns fetched messages into LaTeX: it converts each
// attachment in memory and prepends the metadata header the editors rely
// on.
package process

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/AVFrisia/frisenbrief-bot/internal/convert"
	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
	"github.com/AVFrisia/frisenbrief-bot/internal/touchup"
)

// Converted is one attachment turned into LaTeX, held in memory so it can
// be attached to a mail.
type Converted struct {
	Name    string
	Content []byte
}

// Convert turns every convertible attachment of msg into LaTeX in memory
// and prepends the metadata header the editors rely on. Images are
// skipped: they stay images, and the daemon forwards their original
// instead. Failures on single attachments are logged and skipped, like
// every other per-attachment problem.
func Convert(msg *fetch.Message) []Converted {
	var files []Converted
	for _, att := range msg.Attachments {
		name := sanitizeFilename(att.Filename)
		if convert.IsImage(extension(name)) {
			// Images stay images: they are skipped before a converter
			// is even looked for.
			slog.Debug("image skipped", "file", name)
			continue
		}
		latex, err := convert.From(extension(name), att.Content)
		if err != nil {
			slog.Warn("conversion failed", "file", name, "error", err)
			continue
		}
		slog.Info("converted", "file", name)
		files = append(files, Converted{Name: texName(name), Content: []byte(header(msg) + latex)})
	}
	return files
}

// Touchup runs latexindent over a converted file held in memory. The
// content is round-tripped through a temporary file because latexindent
// only works on paths. A missing or failing latexindent returns the input
// unchanged.
func Touchup(name string, latex []byte) []byte {
	dir, err := os.MkdirTemp("", "frisenbrief-")
	if err != nil {
		slog.Warn("could not create the temporary folder, skipping the formatting", "error", err)
		return latex
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, latex, 0o644); err != nil {
		slog.Warn("could not write the temporary LaTeX file, skipping the formatting", "file", path, "error", err)
		return latex
	}
	touchup.File(path)
	formatted, err := os.ReadFile(path)
	if err != nil {
		slog.Warn("could not read the formatted file", "file", path, "error", err)
		return latex
	}
	return formatted
}

// header is the metadata comment prepended to every converted file. Line
// breaks in the metadata are flattened so a header value cannot inject
// further LaTeX comment lines.
func header(msg *fetch.Message) string {
	return fmt.Sprintf("%% Von: %s\r\n%% Betreff: %s\r\n", flatten(msg.Sender), flatten(msg.Subject))
}

// flatten replaces line breaks with spaces.
func flatten(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

// extension returns the lowercased extension of name without the dot.
func extension(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

// texName maps an attachment name onto the name of its .tex output file.
func texName(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + ".tex"
}
