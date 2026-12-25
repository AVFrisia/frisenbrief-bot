package fetch

import (
	"strings"
	"testing"
	"time"

	imap "github.com/emersion/go-imap/v2"
)

func TestEnvelopeMatches(t *testing.T) {
	since := time.Date(2021, 10, 1, 0, 0, 0, 0, time.UTC)
	// parseEnvelope lowercases envelope.to and Stream lowercases the
	// filter value once, so matches always sees lowercase on both sides.
	sentTo := strings.ToLower("frisenbrief@avfrisia.de")

	tests := []struct {
		name string
		env  envelope
		want bool
	}{
		{
			name: "recipient match among other addresses",
			env:  envelope{to: "juergen@example.org frisenbrief@avfrisia.de", date: since.AddDate(0, 1, 0)},
			want: true,
		},
		{
			name: "delivered-to counts as recipient",
			env:  envelope{to: "forward@stud.uni-hannover.de frisenbrief@avfrisia.de", date: since.AddDate(0, 1, 0)},
			want: true,
		},
		{
			name: "wrong recipient",
			env:  envelope{to: "someone@example.org", date: since.AddDate(0, 1, 0)},
			want: false,
		},
		{
			name: "missing date",
			env:  envelope{to: "frisenbrief@avfrisia.de"},
			want: false,
		},
		{
			name: "date before deadline",
			env:  envelope{to: "frisenbrief@avfrisia.de", date: since.Add(-time.Hour)},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, reason := tt.env.matches(sentTo, since)
			if ok != tt.want {
				t.Errorf("matches = %v (%s), want %v", ok, reason, tt.want)
			}
			if !tt.want && reason == "" {
				t.Error("rejection without reason")
			}
		})
	}
}

func TestEnvelopeMatchesWithoutFilter(t *testing.T) {
	since := time.Date(2021, 10, 1, 0, 0, 0, 0, time.UTC)

	// An empty sentTo disables the recipient check; the date check
	// still applies.
	for _, tt := range []struct {
		name string
		env  envelope
		want bool
	}{
		{name: "any recipient passes", env: envelope{to: "someone@example.org", date: since.AddDate(0, 1, 0)}, want: true},
		{name: "missing date", env: envelope{to: "someone@example.org"}, want: false},
		{name: "date before deadline", env: envelope{to: "someone@example.org", date: since.Add(-time.Hour)}, want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ok, reason := tt.env.matches("", since)
			if ok != tt.want {
				t.Errorf("matches = %v (%s), want %v", ok, reason, tt.want)
			}
			if !tt.want && reason == "" {
				t.Error("rejection without reason")
			}
		})
	}
}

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
