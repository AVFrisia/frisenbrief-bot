package fetch

import (
	"slices"
	"testing"

	imap "github.com/emersion/go-imap/v2"
)

func TestSeqBatches(t *testing.T) {
	tests := []struct {
		name  string
		total uint32
		want  []string
	}{
		{"empty folder", 0, nil},
		{"less than one batch", 3, []string{"1:3"}},
		{"exactly one batch", 100, []string{"1:100"}},
		{"two full batches", 200, []string{"1:100", "101:200"}},
		{"partial last batch", 101, []string{"1:100", "101"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sets := seqBatches(tt.total)
			var got []string
			for _, set := range sets {
				got = append(got, set.String())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("seqBatches(%d) = %v, want %v", tt.total, got, tt.want)
			}
		})
	}
}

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
