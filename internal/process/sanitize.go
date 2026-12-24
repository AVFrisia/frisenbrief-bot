package process

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxFilenameLen is the usual limit for a single file name component.
const maxFilenameLen = 255

// unnamed is the fallback for names that sanitize to nothing.
const unnamed = "unbenannt"

// sanitizeFilename makes name safe to use as a file or directory name:
// path separators and control characters become underscores, runs of them
// are collapsed, surrounding spaces and dots are trimmed and the result is
// truncated to 255 bytes, keeping the file extension. Empty or dangerous
// results ("", ".", "..") become "unbenannt".
func sanitizeFilename(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	lastUnderscore := false
	for _, r := range name {
		if r == '/' || r == '\\' || r == 0 || unicode.IsControl(r) {
			// Collapse runs of replacements into a single underscore.
			if !lastUnderscore {
				b.WriteByte('_')
				lastUnderscore = true
			}
			continue
		}
		b.WriteRune(r)
		lastUnderscore = false
	}

	s := strings.TrimSpace(b.String())
	s = strings.TrimRight(s, ".")
	if s == "" || s == "." || s == ".." {
		return unnamed
	}
	return truncateToLen(s, maxFilenameLen)
}

// maxExtLen bounds the length of an extension kept across truncation
// (".jpeg" is the longest common one), so a fake extension cannot
// swallow the whole byte budget.
const maxExtLen = 5

// truncateToLen cuts s to at most max bytes, keeping the file extension
// when it has to cut: a truncated attachment name should still denote
// the same file type.
func truncateToLen(s string, max int) string {
	if len(s) <= max {
		return s
	}
	ext := filepath.Ext(s)
	if ext == "" || len(ext) > maxExtLen || len(ext) >= len(s) {
		return truncate(s, max)
	}
	if stem := truncate(strings.TrimSuffix(s, ext), max-len(ext)); stem != "" {
		return stem + ext
	}
	return truncate(s, max)
}

// truncate cuts s to at most max bytes without splitting a rune.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	var b strings.Builder
	b.Grow(max)
	n := 0
	for _, r := range s {
		size := utf8.RuneLen(r)
		if n+size > max {
			break
		}
		b.WriteRune(r)
		n += size
	}
	return b.String()
}
