package fetch

import "testing"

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
	if msg.Recipient != "frisenbrief@avfrisia.de" {
		t.Errorf("Recipient = %q", msg.Recipient)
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
	if msg.Recipient != "" {
		t.Errorf("Recipient = %q, want empty when the mail has no To header", msg.Recipient)
	}
	if len(msg.Attachments) != 0 {
		t.Errorf("got %d attachments, want 0", len(msg.Attachments))
	}
}
