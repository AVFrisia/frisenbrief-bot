package process

import (
	"log/slog"
	"regexp"
	"strings"

	"github.com/AVFrisia/frisenbrief-bot/internal/convert"
	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
)

// Some contributors mail their article as the mail body instead of an
// attachment. The body pass turns such mails into LaTeX exactly like an
// attachment would be converted: the daemon applies it to
// attachment-less mails whose body carries at least --body-min-words
// words, preferring the HTML part (it preserves more of the author's
// structure) and falling back to the plain part.

var (
	// htmlComments matches HTML comments, including multi-line ones.
	htmlComments = regexp.MustCompile(`(?s)<!--.*?-->`)
	// htmlTags matches a single tag, so replacing every match with a
	// space keeps the words between tags apart.
	htmlTags = regexp.MustCompile(`<[^>]*>`)
)

// BodyWords counts the whitespace-separated words of a mail body. The
// plain part is counted when the mail carries one — it is what the
// author wrote; otherwise the tags are stripped from the HTML part so
// the markup does not inflate the count. Zero when the mail has no text
// part at all.
func BodyWords(msg *fetch.Message) int {
	if len(msg.TextBody) > 0 {
		return countWords(string(msg.TextBody))
	}
	if len(msg.HTMLBody) > 0 {
		return countWords(stripHTMLTags(string(msg.HTMLBody)))
	}
	return 0
}

// ConvertBody turns a mail body into LaTeX the way an attachment would
// be converted: HTML goes through pandoc, plain text through the text
// route. The file name derives from the subject, so the editors receive
// a document named after the contribution. ok is false when the mail has
// no text part or the conversion fails — like a failing attachment
// conversion, only a warning, and the daemon forwards the original body
// without a converted file.
func ConvertBody(msg *fetch.Message) (Converted, bool) {
	ext, content, ok := preferredBody(msg)
	if !ok {
		return Converted{}, false
	}
	latex, err := convert.From(ext, content)
	if err != nil {
		slog.Warn("conversion failed", "file", bodyName(msg, ext), "error", err)
		return Converted{}, false
	}
	slog.Info("converted", "file", bodyName(msg, "tex"))
	return Converted{Name: bodyName(msg, "tex"), Content: []byte(latex)}, true
}

// OriginalBody returns the body a body submission forwards as its
// original alongside the converted file: the HTML part as
// <Subject>.html when present, the plain part as <Subject>.txt
// otherwise. ok is false when the mail has no text part.
func OriginalBody(msg *fetch.Message) (name string, content []byte, ok bool) {
	ext, content, ok := preferredBody(msg)
	if !ok {
		return "", nil, false
	}
	return bodyName(msg, ext), content, true
}

// preferredBody returns the body part the pipeline starts from: the
// HTML part when the mail carries one, the plain part otherwise. ok is
// false when the mail has no text part.
func preferredBody(msg *fetch.Message) (ext string, content []byte, ok bool) {
	if len(msg.HTMLBody) > 0 {
		return "html", msg.HTMLBody, true
	}
	if len(msg.TextBody) > 0 {
		return "txt", msg.TextBody, true
	}
	return "", nil, false
}

// bodyName derives a file name for a body submission from the subject:
// the converted body becomes <Subject>.tex, the extracted original
// <Subject>.html or <Subject>.txt. The sanitizing keeps hostile
// subjects from smuggling path separators into the attachment name;
// a subject that sanitizes to nothing becomes "unbenannt".
func bodyName(msg *fetch.Message, ext string) string {
	return sanitizeFilename(msg.Subject) + "." + ext
}

// stripHTMLTags removes comments and tags so the word count sees the
// text a reader sees. Entities stay as they are: the threshold is a
// heuristic, not a parse.
func stripHTMLTags(html string) string {
	html = htmlComments.ReplaceAllString(html, " ")
	return htmlTags.ReplaceAllString(html, " ")
}

// countWords splits on runs of whitespace: the common denominator of
// what a reader and a text processor consider a word.
func countWords(s string) int {
	return len(strings.Fields(s))
}
