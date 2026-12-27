package convert

import (
	"log/slog"
	"strings"
	"unicode"
	"unicode/utf8"
)

// escape converts UTF-8 text to LaTeX source: ASCII characters that are
// special to LaTeX are escaped, known Unicode characters are mapped to
// their LaTeX macros, and unknown characters are dropped (the old bot's
// unicode_to_latex with unknown_char_policy="ignore"). The number of
// dropped characters is reported through the debug log.
func escape(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 16)
	dropped := 0

	for _, r := range s {
		switch {
		case r < utf8.RuneSelf:
			// ASCII fast path: plain characters are the overwhelmingly
			// common case and must not pay for the unicode table lookup.
			if escaped := asciiSpecial[r]; escaped != "" {
				b.WriteString(escaped)
			} else if !unicode.IsControl(r) || r == '\n' || r == '\t' {
				b.WriteByte(byte(r))
			} else {
				dropped++
			}
		default:
			if macro := unicodeMacros[r]; macro != "" {
				b.WriteString(macro)
			} else {
				dropped++
			}
		}
	}

	out := b.String()
	if dropped > 0 {
		slog.Debug("dropped unconvertible characters", "count", dropped)
	}
	return out
}

// asciiSpecial holds the LaTeX escapes for the ASCII characters that LaTeX
// treats as commands, indexed by rune so lookups are plain array accesses.
var asciiSpecial = [utf8.RuneSelf]string{
	'\\': `\textbackslash{}`,
	'{':  `\{`,
	'}':  `\}`,
	'$':  `\$`,
	'&':  `\&`,
	'%':  `\%`,
	'#':  `\#`,
	'_':  `\_`,
	'^':  `\textasciicircum{}`,
	'~':  `\textasciitilde{}`,
}

// unicodeMacros maps common Unicode characters to LaTeX macros. Quotation
// macros (\glqq, …) come from babel ngerman, which the Frisenbrief
// preamble loads.
var unicodeMacros = map[rune]string{
	// German umlauts and sharp s
	'ä': `\"a`, 'ö': `\"o`, 'ü': `\"u`, 'ß': `\ss{}`,
	'Ä': `\"A`, 'Ö': `\"O`, 'Ü': `\"U`,

	// Accented Latin (lower case)
	'á': `\'a`, 'à': "`a", 'â': `\^a`, 'å': `\aa{}`,
	'é': `\'e`, 'è': "`e", 'ê': `\^e`, 'ë': `\"e`,
	'í': `\'i`, 'ì': "`i", 'î': `\^i`, 'ï': `\"i`,
	'ó': `\'o`, 'ò': "`o", 'ô': `\^o`, 'õ': `\~o`,
	'ú': `\'u`, 'ù': "`u", 'û': `\^u`,
	'ý': `\'y`, 'ÿ': `\"y`, 'ñ': `\~n`, 'ç': `\c{c}`,

	// Accented Latin (upper case)
	'Á': `\'A`, 'À': "`A", 'Â': `\^A`, 'Å': `\AA{}`,
	'É': `\'E`, 'È': "`E", 'Ê': `\^E`, 'Ë': `\"E`,
	'Í': `\'I`, 'Ì': "`I", 'Î': `\^I`, 'Ï': `\"I`,
	'Ó': `\'O`, 'Ò': "`O", 'Ô': `\^O`, 'Õ': `\~O`,
	'Ú': `\'U`, 'Ù': "`U", 'Û': `\^U`,
	'Ý': `\'Y`, 'Ñ': `\~N`, 'Ç': `\c{C}`,

	// Ligatures and special letters
	'œ': `\oe{}`, 'Œ': `\OE{}`,
	'æ': `\ae{}`, 'Æ': `\AE{}`,
	'ø': `\o{}`, 'Ø': `\O{}`,

	// Quotation marks (German style)
	'„': `\glqq{}`, '“': `\grqq{}`,
	'‚': `\glq{}`, '’': `'`,
	'«': `\guillemotleft{}`, '»': `\guillemotright{}`,
	'‹': `\guilsinglleft{}`, '›': `\guilsinglright{}`,

	// Dashes and dots
	'–': `--`, '—': `---`, '…': `\ldots{}`,

	// Symbols
	'°': `\textdegree{}`, '€': `\texteuro{}`,
	'±': `\textpm{}`, '×': `\texttimes{}`, '÷': `\textdiv{}`,
	'·': `\textperiodcentered{}`, '•': `\textbullet{}`,
	'©': `\copyright{}`, '®': `\textregistered{}`, '™': `\texttrademark{}`,

	// Whitespace
	'\u00a0': `~`, // non-breaking space (U+00A0)
	'\u00ad': "",  // soft hyphen (U+00AD): invisible, drop it
}
