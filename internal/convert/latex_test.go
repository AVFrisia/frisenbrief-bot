package convert

import "testing"

func TestEscape(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"Hallo Welt", "Hallo Welt"},
		{"100% & mehr", `100\% \& mehr`},
		{"a_b$c#d", `a\_b\$c\#d`},
		{"Mähdrescher", `M\"ahdrescher`},
		{"GRÜßE", `GR\"U\ss{}E`},
		{" Müller", ` M\"uller`},
		{"„Zitat“", `\glqq{}Zitat\grqq{}`},
		{"Zwischenraum – Gedankenstrich", "Zwischenraum -- Gedankenstrich"},
		{"Ende…", `Ende\ldots{}`},
		{"50 °C", `50 \textdegree{}C`},
		{"Kosten: 5 €", `Kosten: 5 \texteuro{}`},
		{"1 & 2 \\ 3", `1 \& 2 \textbackslash{} 3`},
		{"^~", `\textasciicircum{}\textasciitilde{}`},
		{"ÄÖÜ", `\"A\"O\"U`},
		{"emoji 🐟 entfällt", `emoji  entf\"allt`},
		{"écolière", `\'ecoli` + "`e" + `re`},
	}
	for _, tt := range tests {
		if got := escape(tt.in); got != tt.want {
			t.Errorf("escape(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestEscapeKeepsNonBreakingSpace(t *testing.T) {
	// U+00A0 must become a LaTeX tie, while ordinary spaces stay spaces.
	if got := escape("a\u00a0b c"); got != `a~b c` {
		t.Errorf("escape = %q, want %q", got, `a~b c`)
	}
}
