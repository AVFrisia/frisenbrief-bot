package state

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// loadStore returns a fresh store backed by a state file in a temporary
// directory.
func loadStore(t *testing.T) *Store {
	t.Helper()
	store, err := Load(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return store
}

// mustAdvance advances store or fails the test.
func mustAdvance(t *testing.T, store *Store, folder string, uidValidity, uid uint32) {
	t.Helper()
	if err := store.Advance(folder, uidValidity, uid); err != nil {
		t.Fatalf("Advance: %v", err)
	}
}

// TestLoadMissingFileIsFresh answers the most common startup case: no
// state file yet, the daemon starts from "now".
func TestLoadMissingFileIsFresh(t *testing.T) {
	store, err := Load(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, known := store.LastUID("INBOX"); known {
		t.Error("fresh store reported a known folder")
	}
}

// TestAdvanceRoundTrip checks that an advance survives a reload: the
// watermark must still be there after a restart.
func TestAdvanceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Advance("INBOX", 42, 7); err != nil {
		t.Fatalf("Advance: %v", err)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	last, known := reloaded.LastUID("INBOX")
	if !known || last != 7 {
		t.Errorf("after reload: last = %d, known = %v, want 7/true", last, known)
	}
	validity, _ := reloaded.UIDValidity("INBOX")
	if validity != 42 {
		t.Errorf("UIDValidity = %d, want 42", validity)
	}
}

// TestAdvanceKeepsMonotonic checks that a lower UID never pulls the
// watermark backwards: an out-of-order report must not un-see mail.
func TestAdvanceKeepsMonotonic(t *testing.T) {
	store := loadStore(t)
	mustAdvance(t, store, "INBOX", 1, 9)
	mustAdvance(t, store, "INBOX", 1, 5)
	if last, _ := store.LastUID("INBOX"); last != 9 {
		t.Errorf("last = %d, want 9 (watermarks never move backwards)", last)
	}
}

// TestAdvanceResetsOnUIDValidityChange checks the folder-rebuild case: a
// changed UIDVALIDITY makes the old watermark meaningless, the entry
// restarts at the given UID instead of sticking to the old maximum.
func TestAdvanceResetsOnUIDValidityChange(t *testing.T) {
	store := loadStore(t)
	mustAdvance(t, store, "INBOX", 1, 9)
	mustAdvance(t, store, "INBOX", 2, 3)
	last, _ := store.LastUID("INBOX")
	if last != 3 {
		t.Errorf("last = %d, want 3 (new UIDVALIDITY starts a new epoch)", last)
	}
	validity, _ := store.UIDValidity("INBOX")
	if validity != 2 {
		t.Errorf("UIDValidity = %d, want 2", validity)
	}
}

// TestSaveIsAtomicInPractice makes sure an advance leaves a parseable
// file and no temporary files behind.
func TestSaveIsAtomicInPractice(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	store, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if err := store.Advance("INBOX", 1, uint32(i)); err != nil {
			t.Fatalf("Advance %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp") {
			t.Errorf("temporary file left behind: %s", entry.Name())
		}
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload after 5 advances: %v", err)
	}
	if last, _ := reloaded.LastUID("INBOX"); last != 5 {
		t.Errorf("last = %d, want 5", last)
	}
}

// TestLoadRejectsCorruptFile makes sure a broken state file is reported
// instead of silently starting from zero: starting from zero would
// forward every mail again.
func TestLoadRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("corrupt state file was accepted")
	}
}

// TestSaveRejectsUnwritablePath makes sure Save reports an unwritable
// location: the daemon refuses to start in that situation.
func TestSaveRejectsUnwritablePath(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "verschollen", "state.json")
	store, err := Load(missing)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Save(); err == nil {
		t.Error("Save succeeded in a missing directory")
	} else if !errors.Is(err, os.ErrNotExist) && !strings.Contains(err.Error(), "could not write the state file") {
		t.Errorf("unexpected error shape: %v", err)
	}
}
