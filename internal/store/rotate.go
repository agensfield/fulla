package store

import (
	"bytes"
	"io/fs"
	"strings"

	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/securefs"
)

// Rotate re-encrypts each distinct retained object exactly once. History
// keeps its logical revisions. The old identity has no ongoing role.
func (s *Store) Rotate() error {
	if len(s.pending) > 0 {
		return fault.New("store.busy", "rotate on a fresh snapshot")
	}
	next, err := New()
	if err != nil {
		return err
	}
	old := s.Key
	changed := map[string]string{}
	for _, v := range s.Vaults {
		for _, r := range v.Revisions {
			for f, id := range r.Fields {
				if changed[id] == "" {
					value, e := s.Value(id)
					if e != nil {
						return e
					}
					replacement, e := next.Put(value)
					if e != nil {
						return e
					}
					check, e := next.Value(replacement)
					ok := e == nil && bytes.Equal(check, value)
					clear(check)
					clear(value)
					if !ok {
						return fault.New("identity.invalid", "could not verify replacement ciphertext")
					}
					changed[id] = replacement
				}
				r.Fields[f] = changed[id]
			}
		}
	}
	for name, g := range s.Groups {
		if len(g.Roster.Decisions) == 0 {
			delete(s.Groups, name)
			continue
		}
		// Preserve membership proof even if the next SSH session must be
		// initiated by this machine. Both decisions publish with the catalog.
		if err = s.decide(g, next.Member(), false, true); err != nil {
			return err
		}
		if err = next.Decide(g, s.Member(), true); err != nil {
			return err
		}
		g.Accept = ""
	}
	s.pending = next.pending
	s.Key = next.Key
	s.Signing = next.Signing
	return s.commit(old, nil)
}

// Only Fulla object filenames are eligible, under the writer lock.
func (s *Store) cleanRotation() error {
	live := map[string]bool{}
	for _, v := range s.Vaults {
		for _, r := range v.Revisions {
			for _, id := range r.Fields {
				live[id] = true
			}
		}
	}
	entries, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".age")
		if ok && entry.Type().IsRegular() && validID(id) && !live[id] {
			if err = s.root.Remove(entry.Name()); err != nil {
				return err
			}
		}
	}
	return securefs.SyncDir(s.root, ".")
}
