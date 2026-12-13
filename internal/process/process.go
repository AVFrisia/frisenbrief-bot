// Package process turns fetched messages into LaTeX files on disk: it
// saves the original attachments, converts each attachment and prepends
// the metadata header the editors rely on.
package process

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/AVFrisia/frisenbrief-bot/internal/convert"
	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
	"github.com/AVFrisia/frisenbrief-bot/internal/touchup"
	"github.com/AVFrisia/frisenbrief-bot/internal/ui"
)

// originalDir is the subfolder that keeps the untouched attachments.
const originalDir = "original"

// Stream runs Email over every message on msgs using a pool of workers,
// touches up every converted file with latexindent and sends each finished
// LaTeX file to the returned channel, which is closed once all messages
// are done. Failures on individual messages or attachments are logged and
// skipped. Touchup runs in the same workers as the conversion: latexindent
// is the slowest subprocess, so serializing it would dominate the runtime.
func Stream(ctx context.Context, msgs <-chan *fetch.Message, outDir string, workers int) <-chan string {
	texFiles := make(chan string)
	g, ctx := errgroup.WithContext(ctx)
	for range workers {
		g.Go(func() error {
			for msg := range msgs {
				for _, path := range Email(outDir, msg) {
					ui.Setf("Formatiere %s …", filepath.Base(path))
					touchup.File(path)
					select {
					case texFiles <- path:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
			return nil
		})
	}
	go func() {
		_ = g.Wait()
		close(texFiles)
	}()
	return texFiles
}

// Email saves an email's attachments and converts them to LaTeX. It
// returns the paths of the created .tex files.
func Email(outDir string, msg *fetch.Message) []string {
	folder := filepath.Join(outDir, sanitizeFilename(msg.Sender), sanitizeFilename(msg.Subject))
	if err := os.MkdirAll(filepath.Join(folder, originalDir), 0o755); err != nil {
		slog.Error("Ordner konnte nicht erstellt werden", "ordner", folder, "fehler", err)
		return nil
	}

	var texFiles []string
	for _, att := range msg.Attachments {
		name := sanitizeFilename(att.Filename)
		saveOriginal(folder, name, att.Content)

		if convert.IsImage(extension(name)) {
			// Images stay images: the archived original is the record, so
			// they are skipped before a converter is even looked for.
			slog.Debug("Bild übersprungen", "datei", name)
			continue
		}

		ui.Setf("Konvertiere %s …", name)
		latex, err := convert.From(extension(name), att.Content)
		if err != nil {
			slog.Warn("Konvertierung fehlgeschlagen", "datei", name, "fehler", err)
			continue
		}
		slog.Info("Konvertiert", "datei", name)

		path := filepath.Join(folder, texName(name))
		if err := os.WriteFile(path, []byte(header(msg)+latex), 0o644); err != nil {
			slog.Error("LaTeX-Datei konnte nicht geschrieben werden", "datei", path, "fehler", err)
			continue
		}
		texFiles = append(texFiles, path)
	}
	return texFiles
}

// saveOriginal writes the untouched attachment into folder/original.
func saveOriginal(folder, name string, content []byte) {
	path := filepath.Join(folder, originalDir, name)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		slog.Error("Original konnte nicht gespeichert werden", "datei", path, "fehler", err)
		return
	}
	slog.Info("Original gespeichert", "datei", name)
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
