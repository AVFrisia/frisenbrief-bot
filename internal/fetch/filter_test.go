package fetch

import (
	"strings"
	"testing"

	imap "github.com/emersion/go-imap/v2"
)

func TestParseEnvelope(t *testing.T) {
	// Recipient headers arrive in any case; the filter relies on
	// parseEnvelope lowercasing them.
	raw := "From: Juergen <juergen@example.org>\r\n" +
		"To: FRISENBRIEF@AVFRISIA.DE\r\n" +
		"Cc: redaktion@avfrisia.de\r\n" +
		"Subject: =?UTF-8?Q?F=C3=B6hre?= & Watt\r\n" +
		"Date: Mon, 15 Nov 2021 10:30:00 +0100\r\n" +
		"Delivered-To: forward@stud.uni-hannover.de\r\n" +
		"\r\n"

	env, err := parseEnvelope(imap.UID(7), []byte(raw))
	if err != nil {
		t.Fatalf("parseEnvelope: %v", err)
	}
	if env.uid != 7 {
		t.Errorf("uid = %d", env.uid)
	}
	if env.from != "Juergen" {
		t.Errorf("from = %q", env.from)
	}
	if env.subject != "Föhre & Watt" {
		t.Errorf("subject = %q", env.subject)
	}
	for _, want := range []string{"frisenbrief@avfrisia.de", "redaktion@avfrisia.de", "forward@stud.uni-hannover.de"} {
		if !strings.Contains(env.to, want) {
			t.Errorf("to = %q, want it to contain %q", env.to, want)
		}
	}
	if env.date.Year() != 2021 || env.date.Month() != 11 {
		t.Errorf("date = %s", env.date)
	}
}
