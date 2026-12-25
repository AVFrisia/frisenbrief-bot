package fetch

import (
	"testing"
)

// TestParseMessageForwardHeaders checks the header fields the daemon's
// forward needs: the conversation threading and the original date.
func TestParseMessageForwardHeaders(t *testing.T) {
	raw := []byte("From: Erika Musterfrau <erika@example.org>\r\n" +
		"Subject: Wattbericht\r\n" +
		"To: frisenbrief@avfrisia.de\r\n" +
		"Date: Wed, 23 Dec 2026 10:00:00 +0100\r\n" +
		"Message-Id: <mail-3@example.org>\r\n" +
		"Reply-To: Vorstand <vorstand@example.org>\r\n" +
		"References: <older@example.org> <original@example.org>\r\n" +
		"\r\n" +
		"Anhang folgt.\r\n")
	msg, err := parseMessage(raw)
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if msg.SenderAddress != "erika@example.org" {
		t.Errorf("SenderAddress = %q, want the bare From address", msg.SenderAddress)
	}
	if msg.MessageID != "<mail-3@example.org>" {
		t.Errorf("MessageID = %q, want the Message-Id header", msg.MessageID)
	}
	if msg.ReplyTo != "vorstand@example.org" {
		t.Errorf("ReplyTo = %q, want the Reply-To address", msg.ReplyTo)
	}
	if msg.References != "<older@example.org> <original@example.org>" {
		t.Errorf("References = %q, want the References header", msg.References)
	}
	if msg.Date != "Wed, 23 Dec 2026 10:00:00 +0100" {
		t.Errorf("Date = %q, want the raw Date header", msg.Date)
	}
}
