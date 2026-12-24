// Package state keeps the daemon's progress across restarts: for every
// watched IMAP folder the UIDVALIDITY it was last seen with and the
// highest UID processed so far. The state file is the daemon's memory —
// without it, every restart would forward everything again.
package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Folder records how far processing has progressed in one IMAP folder.
type Folder struct {
	UIDValidity uint32 `json:"uidvalidity"`
	LastUID     uint32 `json:"last_uid"`
}

// Store holds the per-folder progress and persists it as JSON. All
// methods are safe for concurrent use: every watched folder has its own
// goroutine.
type Store struct {
	mu      sync.Mutex
	path    string
	folders map[string]Folder
}

// Load reads the state file at path. A missing file is not an error: a
// fresh store is returned and the daemon starts from "now".
func Load(path string) (*Store, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Store{path: path, folders: map[string]Folder{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Zustandsdatei %s konnte nicht gelesen werden: %w", path, err)
	}
	var store Store
	if err := json.Unmarshal(raw, &store.folders); err != nil {
		return nil, fmt.Errorf("Zustandsdatei %s ist beschädigt: %w", path, err)
	}
	if store.folders == nil {
		store.folders = map[string]Folder{}
	}
	store.path = path
	return &store, nil
}

// LastUID returns the highest processed UID of folder, and whether the
// folder is known at all.
func (s *Store) LastUID(folder string) (uint32, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.folders[folder]
	return entry.LastUID, ok
}

// UIDValidity returns the UIDVALIDITY the folder was last seen with, and
// whether the folder is known at all.
func (s *Store) UIDValidity(folder string) (uint32, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.folders[folder]
	return entry.UIDValidity, ok
}

// Advance records that folder was processed up to uid under the given
// UIDVALIDITY and saves the state file. A changed UIDVALIDITY resets the
// entry first: after a folder rebuild the old UIDs are meaningless. UIDs
// never move backwards. The in-memory state is always updated; a failed
// save is returned so the caller can decide how loudly to complain.
func (s *Store) Advance(folder string, uidValidity, uid uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, known := s.folders[folder]
	switch {
	case !known || entry.UIDValidity != uidValidity:
		s.folders[folder] = Folder{UIDValidity: uidValidity, LastUID: uid}
	case uid > entry.LastUID:
		entry.LastUID = uid
		s.folders[folder] = entry
	}
	return s.saveLocked()
}

// Save writes the state file. The daemon calls it once at startup to
// fail fast on an unwritable state path: a state file that cannot be
// written silently voids the guarantee that no mail is forwarded twice.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

// saveLocked writes the state file atomically: a temporary file in the
// same directory is filled, synced and renamed, so a crash mid-write
// leaves either the old or the new file, never a truncated one.
func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.folders, "", "  ")
	if err != nil {
		return err // string keys and plain values: marshalling cannot fail
	}
	raw = append(raw, '\n')

	dir, base := filepath.Split(s.path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, base+".tmp*")
	if err != nil {
		return fmt.Errorf("Zustandsdatei %s konnte nicht geschrieben werden: %w", s.path, err)
	}
	tmpName := tmp.Name()
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err == nil {
		err = os.Rename(tmpName, s.path)
	} else {
		_ = os.Remove(tmpName)
	}
	if err != nil {
		return fmt.Errorf("Zustandsdatei %s konnte nicht geschrieben werden: %w", s.path, err)
	}
	return nil
}
