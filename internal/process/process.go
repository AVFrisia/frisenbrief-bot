// Package process turns fetched messages into LaTeX: it converts each
// attachment in memory. The metadata header the editors rely on is
// attached afterwards, once the text is final (see Header).
package process

import (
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

// Convert turns every convertible attachment of msg into LaTeX in
// memory. The metadata header is deliberately not part of the result:
// the daemon attaches Header to the finished file, after every pass
// that could reformat or rewrite the text — neither latexindent nor the
// LLM ever see or touch the editor metadata. Images are skipped: they
// stay images, and the daemon forwards their original instead.
// Failures on single attachments are logged and skipped, like every
// other per-attachment problem.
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
		files = append(files, Converted{Name: texName(name), Content: []byte(latex)})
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

// Header is the metadata comment every converted file carries: who sent
// the mail and what its subject is. Line breaks in the metadata are
// flattened so a header value cannot inject further LaTeX comment
// lines. The daemon attaches it to the finished file, after every pass
// that could reformat or rewrite the text.
func Header(msg *fetch.Message) string {
	return "% Von: " + flatten(msg.Sender) + "\r\n% Betreff: " + flatten(msg.Subject) + "\r\n"
}

// Stamp marks a corrected file as processed by the named model: the
// notice comment is prepended to the text, and the daemon attaches the
// metadata header above it afterwards, so the finished LaTeX reads Von,
// Betreff, Processed-by and then the text. The model name is flattened
// like the header values, so it cannot inject further LaTeX comment
// lines.
func Stamp(content []byte, model string) []byte {
	notice := []byte("% Processed by " + flatten(model) + "\r\n")
	out := make([]byte, 0, len(notice)+len(content))
	out = append(out, notice...)
	return append(out, content...)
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
