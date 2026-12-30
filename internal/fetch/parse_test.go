package fetch

import (
	"slices"
	"testing"
)

// sampleMail is a multipart mail with an inline image attachment, the way
// mail clients commonly embed pictures.
const sampleMail = "From: =?UTF-8?Q?J=C3=BCrgen_M=C3=BCller?= <juergen@example.org>\r\n" +
	"Subject: =?UTF-8?Q?Frisenbrief:_F=C3=B6hre_&_Watt?= \r\n" +
	"To: frisenbrief@avfrisia.de\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=BOUNDARY\r\n" +
	"\r\n" +
	"--BOUNDARY\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"\r\n" +
	"Anbei der Artikel.\r\n" +
	"--BOUNDARY\r\n" +
	"Content-Type: image/jpeg\r\n" +
	"Content-Disposition: inline; filename=\"foto.jpg\"\r\n" +
	"Content-Transfer-Encoding: base64\r\n" +
	"\r\n" +
	"aGVsbG8=\r\n" +
	"--BOUNDARY--\r\n"

func TestParseMessage(t *testing.T) {
	msg, err := parseMessage([]byte(sampleMail))
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}

	if msg.Subject != "Frisenbrief: Föhre & Watt" {
		t.Errorf("Subject = %q", msg.Subject)
	}
	if msg.Sender != "Jürgen Müller" {
		t.Errorf("Sender = %q", msg.Sender)
	}
	if len(msg.Recipients) != 1 || msg.Recipients[0] != "frisenbrief@avfrisia.de" {
		t.Errorf("Recipients = %v, want [frisenbrief@avfrisia.de]", msg.Recipients)
	}
	if len(msg.Attachments) != 1 {
		t.Fatalf("got %d attachments, want 1", len(msg.Attachments))
	}
	att := msg.Attachments[0]
	if att.Filename != "foto.jpg" {
		t.Errorf("Filename = %q", att.Filename)
	}
	if string(att.Content) != "hello" {
		t.Errorf("Content = %q", att.Content)
	}
}

func TestParseMessageDefaults(t *testing.T) {
	msg, err := parseMessage([]byte("From: noreply@example.org\r\n\r\nText\r\n"))
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if msg.Subject != noSubject {
		t.Errorf("Subject = %q, want %q", msg.Subject, noSubject)
	}
	if msg.Sender != "noreply@example.org" {
		t.Errorf("Sender = %q, want the address when no display name is set", msg.Sender)
	}
	if len(msg.Recipients) != 0 {
		t.Errorf("Recipients = %v, want empty when the mail has no recipient headers", msg.Recipients)
	}
	if len(msg.Attachments) != 0 {
		t.Errorf("got %d attachments, want 0", len(msg.Attachments))
	}
	if string(msg.TextBody) != "Text\r\n" {
		t.Errorf("TextBody = %q, want the single-part body", msg.TextBody)
	}
	if msg.HTMLBody != nil {
		t.Errorf("HTMLBody = %q, want nil for a plain mail", msg.HTMLBody)
	}
}

// TestParseMessageRecipientsOrder checks the priority order of the
// collected recipients: the addresses the sender explicitly chose come
// before the envelope traces, duplicates are dropped, and the
// Auto-Submitted header is carried through.
func TestParseMessageRecipientsOrder(t *testing.T) {
	raw := "From: noreply@example.org\r\n" +
		"To: Gruppe Zwei <zwei@example.org>, eine@example.org\r\n" +
		"Cc: eine@example.org, cc@example.org\r\n" +
		"Delivered-To: frisenbrief@avfrisia.de\r\n" +
		"X-Original-To: original@example.net\r\n" +
		"Auto-Submitted: auto-replied\r\n" +
		"\r\nText\r\n"
	msg, err := parseMessage([]byte(raw))
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	want := []string{"zwei@example.org", "eine@example.org", "cc@example.org",
		"frisenbrief@avfrisia.de", "original@example.net"}
	if !slices.Equal(msg.Recipients, want) {
		t.Errorf("Recipients = %v, want %v", msg.Recipients, want)
	}
	if msg.AutoSubmitted != "auto-replied" {
		t.Errorf("AutoSubmitted = %q, want auto-replied", msg.AutoSubmitted)
	}
}

// bodyAlternativeMail is a multipart/alternative mail: the same body as
// plain text and as HTML, the way mail clients commonly compose.
const bodyAlternativeMail = "From: noreply@example.org\r\n" +
	"To: frisenbrief@avfrisia.de\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/alternative; boundary=ALTERNATIVE\r\n" +
	"\r\n" +
	"--ALTERNATIVE\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"\r\n" +
	"Erster Absatz mit Wattwanderung.\r\n" +
	"--ALTERNATIVE\r\n" +
	"Content-Type: text/html; charset=utf-8\r\n" +
	"\r\n" +
	"<p>Erster <b>Absatz</b> mit Wattwanderung.</p>\r\n" +
	"--ALTERNATIVE--\r\n"

// TestParseMessageBodyAlternative checks that both alternatives of a
// multipart/alternative mail are kept: the body submission path prefers
// the HTML part and falls back to the plain one.
func TestParseMessageBodyAlternative(t *testing.T) {
	msg, err := parseMessage([]byte(bodyAlternativeMail))
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if string(msg.TextBody) != "Erster Absatz mit Wattwanderung." {
		t.Errorf("TextBody = %q", msg.TextBody)
	}
	if string(msg.HTMLBody) != "<p>Erster <b>Absatz</b> mit Wattwanderung.</p>" {
		t.Errorf("HTMLBody = %q", msg.HTMLBody)
	}
	if len(msg.Attachments) != 0 {
		t.Errorf("got %d attachments, want 0 (text parts are no attachments)", len(msg.Attachments))
	}
}

// TestParseMessageBodyHTMLOnly checks a mail that carries only an HTML
// body: it is kept even without a plain alternative.
func TestParseMessageBodyHTMLOnly(t *testing.T) {
	raw := "From: noreply@example.org\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"\r\n" +
		"<p>Hallihallo</p>\r\n"
	msg, err := parseMessage([]byte(raw))
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if string(msg.HTMLBody) != "<p>Hallihallo</p>\r\n" {
		t.Errorf("HTMLBody = %q", msg.HTMLBody)
	}
	if msg.TextBody != nil {
		t.Errorf("TextBody = %q, want nil for an HTML-only mail", msg.TextBody)
	}
}

// TestParseMessageBodyFirstPartWins checks that a second HTML part does
// not overwrite the first: the first text/html part is the body.
func TestParseMessageBodyFirstPartWins(t *testing.T) {
	raw := "From: noreply@example.org\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=DUP\r\n" +
		"\r\n" +
		"--DUP\r\n" +
		"Content-Type: text/html\r\n" +
		"\r\n" +
		"<p>erster</p>\r\n" +
		"--DUP\r\n" +
		"Content-Type: text/html\r\n" +
		"\r\n" +
		"<p>zweiter</p>\r\n" +
		"--DUP--\r\n"
	msg, err := parseMessage([]byte(raw))
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if string(msg.HTMLBody) != "<p>erster</p>" {
		t.Errorf("HTMLBody = %q, want the first HTML part", msg.HTMLBody)
	}
}

// TestParseMessageBodySkipsAnonymousParts checks that a non-text part
// without a filename is dropped, not captured as a body.
func TestParseMessageBodySkipsAnonymousParts(t *testing.T) {
	raw := "From: noreply@example.org\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=MIX\r\n" +
		"\r\n" +
		"--MIX\r\n" +
		"Content-Type: application/octet-stream\r\n" +
		"\r\n" +
		"bin\xe4r\r\n" +
		"--MIX\r\n" +
		"Content-Type: text/plain\r\n" +
		"\r\n" +
		"Der Text\r\n" +
		"--MIX--\r\n"
	msg, err := parseMessage([]byte(raw))
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if len(msg.Attachments) != 0 {
		t.Errorf("got %d attachments, want 0 (the anonymous part is dropped)", len(msg.Attachments))
	}
	if string(msg.TextBody) != "Der Text" {
		t.Errorf("TextBody = %q", msg.TextBody)
	}
}

// TestBodyMediaType checks the Content-Type fallback: a missing or
// unparsable header means plain text per RFC 5322.
func TestBodyMediaType(t *testing.T) {
	tests := []struct {
		header string
		want   string
	}{
		{header: "", want: "text/plain"},
		{header: "text/plain; charset=utf-8", want: "text/plain"},
		{header: "text/html; charset=utf-8", want: "text/html"},
		{header: "APPLICATION/PDF", want: "application/pdf"},
		{header: ";;;", want: "text/plain"},
	}
	for _, tt := range tests {
		if got := bodyMediaType(tt.header); got != tt.want {
			t.Errorf("bodyMediaType(%q) = %q, want %q", tt.header, got, tt.want)
		}
	}
}
