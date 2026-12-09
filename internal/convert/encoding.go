package convert

import (
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/saintfish/chardet"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/ianaindex"
)

// text decodes plain text of unknown encoding and converts it to LaTeX.
// Encoding detection exists because attachments written with Windows
// Notepad frequently arrive in Windows-1252.
func text(content []byte) string {
	return escape(decode(content))
}

// decode detects the charset of content and decodes it to UTF-8.
// Valid UTF-8 is used as-is; detection only runs on legacy bytes, which
// exist because attachments written with Windows Notepad frequently
// arrive in Windows-1252. Undecodable bytes become U+FFFD instead of
// failing the whole conversion.
func decode(content []byte) string {
	if utf8.Valid(content) {
		return string(content)
	}
	charset := ""
	if result, err := chardet.NewTextDetector().DetectBest(content); err == nil {
		charset = result.Charset
	}
	return decodeAs(content, charset)
}

// decodeAs decodes content using the named charset. ISO-8859-1 is decoded
// as Windows-1252: detection tools report the former for the latter (a
// strict superset for printable characters) all the time.
func decodeAs(content []byte, charset string) string {
	tryDecode := func(e encoding.Encoding) (string, bool) {
		if e == nil {
			return "", false
		}
		out, err := e.NewDecoder().Bytes(content)
		if err != nil {
			return "", false
		}
		return string(out), true
	}

	switch strings.ToLower(charset) {
	case "", "utf-8", "ascii", "us-ascii":
		return strings.ToValidUTF8(string(content), string(utf8.RuneError))
	case "iso-8859-1":
		if s, ok := tryDecode(charmap.Windows1252); ok {
			return s
		}
	default:
		if e, err := ianaindex.IANA.Encoding(strings.ToLower(charset)); err == nil {
			if s, ok := tryDecode(e); ok {
				return s
			}
		}
	}

	slog.Debug("Zeichensatz konnte nicht dekodiert werden, verwende UTF-8", "charset", charset)
	return strings.ToValidUTF8(string(content), string(utf8.RuneError))
}
