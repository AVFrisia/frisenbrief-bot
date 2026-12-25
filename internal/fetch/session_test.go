package fetch

import (
	"testing"
)

// TestNewSinceSkipsRedeliveredLastMessage covers the RFC 3501 trap: an
// "n:*" fetch always includes the newest message of the mailbox, even
// when n is past every UID. The watermark must not re-see it, or the
// newest Frisenbrief would be forwarded again on every poll.
func TestNewSinceSkipsRedeliveredLastMessage(t *testing.T) {
	envs := []envelope{
		{uid: 41, to: "frisenbrief@avfrisia.de"}, // re-delivered by "42:*"
		{uid: 42, to: "liste@example.org"},       // new, but rejected by the filter
		{uid: 43, to: "frisenbrief@avfrisia.de"}, // new and matching
	}
	uids, highest := newSince(envs, 41, "frisenbrief@avfrisia.de")
	if len(uids) != 1 || uids[0] != 43 {
		t.Errorf("uids = %v, want [43] (UID 41 is at the watermark)", uids)
	}
	if highest != 43 {
		t.Errorf("highest = %d, want 43", highest)
	}
}

// TestNewSinceNothingNew covers the quiet poll: no envelopes, or only
// ones at the watermark, leave the batch empty and the highest UID at
// zero so the watermark never regresses.
func TestNewSinceNothingNew(t *testing.T) {
	uids, highest := newSince(nil, 7, "frisenbrief@avfrisia.de")
	if uids != nil || highest != 0 {
		t.Errorf("empty input gave %v/%d, want nil/0", uids, highest)
	}
	uids, highest = newSince([]envelope{{uid: 7, to: "frisenbrief@avfrisia.de"}}, 7, "frisenbrief@avfrisia.de")
	if uids != nil || highest != 0 {
		t.Errorf("watermark-equal mail gave %v/%d, want nil/0", uids, highest)
	}
}

// TestNewSinceMatchesCaseInsensitive checks that the recipient filter
// lowercases the filter side; the envelope side arrives lowercased from
// parseEnvelope, like everywhere else in the filter pipeline.
func TestNewSinceMatchesCaseInsensitive(t *testing.T) {
	envs := []envelope{
		{uid: 9, to: "frisenbrief@avfrisia.de x@example.org"},
		{uid: 10, to: "nirgendwo@example.org"},
	}
	uids, highest := newSince(envs, 0, "FRISENBRIEF@AVFRISIA.de")
	if len(uids) != 1 || uids[0] != 9 {
		t.Errorf("uids = %v, want [9]", uids)
	}
	if highest != 10 {
		t.Errorf("highest = %d, want 10 (rejected mails count as examined)", highest)
	}
}

// TestNewSinceWithoutFilter checks that an empty sentTo keeps every new
// mail: the daemon without --sent-to processes everything that arrives.
func TestNewSinceWithoutFilter(t *testing.T) {
	envs := []envelope{
		{uid: 9, to: "frisenbrief@avfrisia.de"},
		{uid: 10, to: "newsletter@example.org"},
	}
	uids, highest := newSince(envs, 0, "")
	if len(uids) != 2 || uids[0] != 9 || uids[1] != 10 {
		t.Errorf("uids = %v, want [9 10]", uids)
	}
	if highest != 10 {
		t.Errorf("highest = %d, want 10", highest)
	}
}
