// Package convert turns attachment bytes into LaTeX source.
package convert

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unicode/utf8"
)

// warningHeader is prepended to files whose formatting could not be
// preserved, so editors know to check the original.
const warningHeader = "% Warning: formatting was not possible.\r\n"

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
		return "", fmt.Errorf("the attachment has no file extension")
	case "tex":
		// Already LaTeX: pass it through unchanged.
		return string(content), nil
	case "txt":
		plain := decode(content)
		if latex, err := reflow([]byte(plain)); err == nil {
			return latex, nil
		}
		slog.Debug("the pandoc reflow failed, keeping the escaped plain text")
		return escape(plain), nil
	case "pdf":
		return fallback("pdftotext", content, "-enc", "UTF-8")
	case "doc":
		return fallback("antiword", content, "-m", "UTF-8.txt")
	}
	formats, err := pandocInputFormats()
	if err != nil {
		return "", fmt.Errorf("pandoc is not available: %w", err)
	}
	if !formats[ext] {
		return "", fmt.Errorf("no converter for .%s", ext)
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
		return "", fmt.Errorf("%s failed: %w", command, err)
	}
	return out, nil
}

// fallback converts with a plain-text extractor. Its output is reflowed
// through pandoc — the extractor's line breaks follow the PDF layout,
// not the paragraphs — and marked as having lost its exact formatting.
// Without pandoc the escaped plain text ships unchanged, like before
// the reflow existed.
func fallback(command string, content []byte, args ...string) (string, error) {
	out, err := runConverter(command, content, args...)
	if err != nil {
		return "", err
	}
	if latex, err := reflow([]byte(normalizeBullets(out))); err == nil {
		return warningHeader + latex, nil
	}
	slog.Debug("the pandoc reflow failed, keeping the escaped plain text")
	return warningHeader + text([]byte(out)), nil
}

// markdownInput is the pandoc reader for plain-text extractor output.
// Word-processor text is not Markdown, so extensions that reinterpret
// ordinary prose are switched off: raw HTML would swallow
// angle-bracketed fragments, which stay literal text and come out
// escaped. Intraword underscores keep their default treatment (literal
// inside words like Backoffice_Bereich), and line breaks stay soft, so
// hard-wrapped lines join into paragraphs and the writer re-wraps them
// at its own column.
const markdownInput = "markdown-raw_html"

// reflow runs pandoc's Markdown reader over plain text and returns
// LaTeX. An error means pandoc is missing or refused the text; the
// caller falls back to the escaped plain text.
func reflow(content []byte) (string, error) {
	return runConverter("pandoc", content, "-f", markdownInput, "-t", "latex")
}

// bulletGlyphs are the characters plain-text extractors use for list
// bullets. A Markdown list needs "-", so the glyphs are normalized
// before the text reaches pandoc; otherwise a bullet line would be
// glued into the surrounding paragraph.
var bulletGlyphs = map[rune]bool{
	'•': true, // U+2022 bullet (pdftotext)
	'·': true, // U+00B7 middle dot
	'‣': true, // U+2023 triangular bullet
	'●': true, // U+25CF black circle
	'○': true, // U+25CB white circle
	'◦': true, // U+25E6 white bullet
}

// normalizeBullets rewrites extractor bullet glyphs into the "-" a
// Markdown list needs, and pads the bullet runs with blank lines: a
// Markdown list needs blank lines around it, and pdftotext emits none —
// without the padding, pandoc glues the bullet lines into the
// surrounding paragraph and the following text into the last item.
// Leading whitespace is kept, so an indented bullet stays indented.
func normalizeBullets(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		glyph, size := utf8.DecodeRuneInString(trimmed)
		if !bulletGlyphs[glyph] {
			continue
		}
		indent := line[:len(line)-len(trimmed)]
		lines[i] = indent + "- " + strings.TrimLeft(trimmed[size:], " ")
	}
	return strings.Join(padBulletRuns(lines), "\n")
}

// isBulletLine reports whether the line starts a list item after the
// glyph rewrite: optional indentation, then "- ".
func isBulletLine(line string) bool {
	return strings.HasPrefix(strings.TrimLeft(line, " \t"), "- ")
}

// padBulletRuns inserts the blank lines a Markdown list needs around
// every run of bullet lines. The checks read the original lines, so a
// run already separated by a blank line is not padded twice.
func padBulletRuns(lines []string) []string {
	out := make([]string, 0, len(lines)+2)
	for i, line := range lines {
		if isBulletLine(line) {
			// First bullet of a run: pad above unless the run starts the
			// text or follows a blank line or another bullet.
			if i > 0 && strings.TrimSpace(lines[i-1]) != "" && !isBulletLine(lines[i-1]) {
				out = append(out, "")
			}
		} else if strings.TrimSpace(line) != "" && i > 0 && isBulletLine(lines[i-1]) {
			// First line after a run: pad above it.
			out = append(out, "")
		}
		out = append(out, line)
	}
	return out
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
