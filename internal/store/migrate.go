package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/securefs"
)

type Imported struct {
	Name     string   `json:"name"`
	Sources  []string `json:"sources"`
	Revision string   `json:"revision"`
	Conflict bool     `json:"conflict"`
}

// Source directories stay read-only. Require quiescent sources and compare
// encrypted inventories again before handing the staged result to Create.
func (s *Store) Migrate(sources []string, ui *crypt.UI) ([]Imported, error) {
	if len(sources) == 0 {
		return nil, fault.Usage("provide --source LABEL=PA_DIR for each quiescent pa store")
	}
	target := s.Vaults["default"]
	byName := map[string][]*Revision{}
	labels := map[string]bool{}
	origins := map[string][]string{}
	var checks []func() error
	for _, source := range sources {
		label, dir, ok := strings.Cut(source, "=")
		if !ok || !validLabel(label) || labels[label] || dir == "" {
			return nil, fault.Usage("use unique --source LABEL=PA_DIR inputs")
		}
		labels[label] = true
		root, err := securefs.Open(dir)
		if err != nil {
			return nil, fault.New("migration.source_invalid", "cannot open source "+label)
		}
		defer root.Close()
		inventory, err := paInventory(root)
		if err != nil {
			return nil, err
		}
		checks = append(checks, func() error {
			now, e := paInventory(root)
			if e != nil || !maps.Equal(inventory, now) {
				return fault.New("migration.changed", "source changed during migration: "+label)
			}
			return nil
		})
		key, err := securefs.Read(root, "identities", 4<<20)
		if err != nil {
			return nil, err
		}
		ids, err := crypt.Identities(key, ui)
		clear(key)
		if err != nil {
			return nil, err
		}
		pub, err := securefs.Read(root, "recipients", 4<<20)
		if err != nil {
			return nil, err
		}
		rs, err := crypt.Recipients(pub, ui)
		if err != nil {
			return nil, err
		}
		if err = crypt.VerifyRecipient(rs, ids); err != nil {
			return nil, err
		}
		for _, path := range slices.Sorted(maps.Keys(inventory)) {
			if !strings.HasPrefix(path, "passwords/") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(path, "passwords/"), ".age")
			data, err := securefs.Read(root, path, crypt.MaxEntryBytes+1<<20)
			if err != nil || sha256.Sum256(data) != inventory[path] {
				return nil, fault.New("migration.changed", "source changed during import")
			}
			value, err := crypt.Decrypt(data, ids)
			if err != nil {
				return nil, err
			}
			var match *Revision
			for _, r := range byName[name] {
				prior, e := s.Value(r.Fields["value"])
				if e != nil {
					return nil, e
				}
				equal := bytes.Equal(prior, value)
				clear(prior)
				if equal {
					match = r
					break
				}
			}
			if match == nil {
				id, e := s.Put(value)
				if e != nil {
					return nil, e
				}
				match = Fork(nil)
				match.Name = name
				match.Fields["value"] = id
				if group := byName[name]; len(group) > 0 {
					match.Entry = group[0].Entry
				}
				if e = target.Append(match, s.Device); e != nil {
					return nil, e
				}
				// Independent sources have no proven common ancestor.
				match.Parents = nil
				byName[name] = append(byName[name], match)
			}
			clear(value)
			origins[match.ID] = append(origins[match.ID], label)
		}
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return nil, err
		}
	}
	if err := target.Index(); err != nil {
		return nil, err
	}
	rows := []Imported{}
	for _, r := range target.Heads(false) {
		rows = append(rows, Imported{r.Name, origins[r.ID], r.ID, target.Conflict(r)})
	}
	return rows, nil
}

func paInventory(root *os.Root) (map[string][32]byte, error) {
	if _, err := root.Lstat("lock"); !errors.Is(err, fs.ErrNotExist) {
		return nil, fault.New("migration.busy", "stop pa writers before migrating")
	}
	files := map[string][32]byte{}
	record := func(path string) error {
		b, err := securefs.Read(root, path, crypt.MaxEntryBytes+1<<20)
		if err != nil {
			return err
		}
		files[path] = sha256.Sum256(b)
		clear(b)
		return nil
	}
	for _, p := range []string{"identities", "recipients"} {
		if err := record(p); err != nil {
			return nil, err
		}
	}
	err := fs.WalkDir(root.FS(), "passwords", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fault.New("migration.unsafe", "symlink in pa tree")
		}
		if d.IsDir() {
			if p == "passwords/.git" {
				return fs.SkipDir
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			return securefs.ValidateInfo(p, info, true)
		}
		if p == "passwords/.gitattributes" {
			return nil
		}
		if !strings.HasSuffix(p, ".age") || !ValidName(strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(p), "passwords/"), ".age")) {
			return fault.New("migration.unexpected", "unexpected file in password directory")
		}
		return record(p)
	})
	return files, err
}
