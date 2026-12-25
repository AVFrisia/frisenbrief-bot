package fetch

import (
	"testing"

	imap "github.com/emersion/go-imap/v2"
)

func TestUidBatches(t *testing.T) {
	if got := uidBatches(nil); len(got) != 0 {
		t.Errorf("uidBatches(nil) returned %d sets, want 0", len(got))
	}

	uids := make([]imap.UID, 101)
	for i := range uids {
		uids[i] = imap.UID(i + 1)
	}
	sets := uidBatches(uids)
	if len(sets) != 2 {
		t.Fatalf("got %d sets, want 2", len(sets))
	}
	if got, want := sets[0].String(), "1:100"; got != want {
		t.Errorf("first set = %q, want %q", got, want)
	}
	if got, want := sets[1].String(), "101"; got != want {
		t.Errorf("second set = %q, want %q", got, want)
	}
}
