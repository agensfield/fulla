package store

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/securefs"
)

// A recovery image carries logical revisions and values, never local keys,
// transport settings or authority over a surviving fleet.
type image struct {
	Format  string
	Created time.Time
	Full    bool
	Vaults  map[string]*Vault
}
type Report struct {
	Created   time.Time      `json:"created"`
	Full      bool           `json:"full"`
	Vaults    map[string]int `json:"vaults"`
	Revisions int            `json:"revisions"`
	Values    int            `json:"values"`
}

func invalidImage() error {
	return fault.New("archive.invalid", "invalid, incomplete or wrong kind of archive")
}
func (im *image) inventory() (Report, []string, error) {
	report := Report{Full: im.Full, Created: im.Created, Vaults: map[string]int{}}
	if im.Format != "fulla/archive/1" || im.Vaults["default"] == nil || (!im.Full && len(im.Vaults) != 1) {
		return report, nil, invalidImage()
	}
	objects := map[string]bool{}
	for name, v := range im.Vaults {
		if !validLabel(name) || v == nil || v.Revisions == nil || !validID(v.ID) || v.Index() != nil {
			return report, nil, invalidImage()
		}
		report.Vaults[name] = len(v.Heads(false))
		report.Revisions += len(v.Revisions)
		for _, r := range v.Revisions {
			if r.Retained {
				return report, nil, invalidImage()
			}
			if !im.Full && (r.Deleted || len(r.Parents) != 0 || v.Conflict(r)) {
				return report, nil, invalidImage()
			}
			if len(r.Fields) > 0 && r.Validate() != nil {
				return report, nil, invalidImage()
			}
			for _, id := range r.Fields {
				objects[id] = true
			}
		}
	}
	report.Values = len(objects)
	return report, slices.Sorted(maps.Keys(objects)), nil
}

func (s *Store) Export(w io.Writer, rs []age.Recipient, full bool, v *Vault, refs []string) (Report, error) {
	im := image{"fulla/archive/1", time.Now().UTC(), full, s.Vaults}
	if full {
		im.Vaults = make(map[string]*Vault, len(s.Vaults))
		for name, src := range s.Vaults {
			dst := *src
			dst.Revisions = make(map[string]*Revision, len(src.Revisions))
			for id, r := range src.Revisions {
				clean := *r
				clean.Audience = nil
				dst.Revisions[id] = &clean
			}
			im.Vaults[name] = &dst
		}
	} else {
		subset := NewVault(false)
		im.Vaults = map[string]*Vault{"default": subset}
		for _, ref := range refs {
			r, err := v.Lookup(ref, "", false)
			if err != nil {
				return Report{}, err
			}
			if v.Conflict(r) {
				return Report{}, fault.New("entry.conflict", "resolve name collisions before transfer")
			}
			if subset.Revisions[r.ID] != nil {
				return Report{}, fault.Usage("duplicate export selection")
			}
			copy := Fork(r)
			copy.Parents = nil
			copy.Audience = nil
			subset.Revisions[r.ID] = copy
		}
		if len(subset.Revisions) == 0 {
			return Report{}, fault.Usage("select entries explicitly")
		}
	}
	report, keys, err := im.inventory()
	if err != nil {
		return report, err
	}
	data, err := json.Marshal(im)
	if err != nil || len(data) > crypt.MaxEntryBytes {
		return report, invalidImage()
	}
	out, err := crypt.EncryptStream(w, rs)
	if err != nil {
		return report, err
	}
	if err = writeBlock(out, data); err != nil {
		return report, err
	}
	for _, id := range keys {
		b, e := s.Value(id)
		if e != nil {
			return report, e
		}
		e = writeBlock(out, b)
		clear(b)
		if e != nil {
			return report, e
		}
	}
	return report, out.Close()
}
func writeBlock(w io.Writer, b []byte) error {
	if err := binary.Write(w, binary.BigEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}
func readBlock(r io.Reader) ([]byte, error) {
	return readLimitedBlock(r, crypt.MaxEntryBytes)
}
func readLimitedBlock(r io.Reader, limit uint32) ([]byte, error) {
	var n uint32
	if binary.Read(r, binary.BigEndian, &n) != nil || n > limit {
		return nil, invalidImage()
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, invalidImage()
	}
	return b, nil
}

// A nil destination verifies the entire authenticated stream, standalone.
// Restore calls this inside Create. Import only commits after authenticated EOF.
func ReadArchive(src io.Reader, ids []age.Identity, full bool, s *Store, v *Vault) (Report, error) {
	in, err := crypt.DecryptStream(src, ids)
	if err != nil {
		return Report{}, err
	}
	b, err := readBlock(in)
	if err != nil {
		return Report{}, err
	}
	var im image
	if json.Unmarshal(b, &im) != nil || im.Full != full {
		return Report{}, invalidImage()
	}
	report, keys, err := im.inventory()
	if err != nil {
		return report, err
	}
	replace := map[string]string{}
	for _, key := range keys {
		value, e := readBlock(in)
		if e != nil {
			return report, e
		}
		if s != nil {
			replace[key], e = s.Put(value)
		}
		clear(value)
		if e != nil {
			return report, e
		}
	}
	if n, e := io.CopyN(io.Discard, in, 1); n != 0 || e != io.EOF {
		return report, invalidImage()
	}
	if s == nil {
		return report, nil
	}
	for _, srcVault := range im.Vaults {
		srcVault.ID = ID()
		for _, r := range srcVault.Revisions {
			r.Audience = nil // restore never carries membership
			for f, id := range r.Fields {
				r.Fields[f] = replace[id]
			}
			if !full {
				if err = v.Available(r.Name, ""); err != nil {
					return report, err
				}
				r.Entry = ID()
				if err = v.Append(r, s.Device); err != nil {
					return report, err
				}
			}
		}
	}
	if full {
		s.Vaults = im.Vaults
	}
	return report, nil
}

func PublishFile(path string, write func(io.Writer) error) error {
	abs, err := securefs.Canonical(path, true)
	if err != nil {
		return err
	}
	parent, err := os.OpenRoot(filepath.Dir(abs))
	if err != nil {
		return err
	}
	defer parent.Close()
	dst := filepath.Base(abs)
	if _, e := parent.Lstat(dst); !os.IsNotExist(e) {
		return fault.New("output.exists", "choose a new output path")
	}
	tmp := ".fulla-" + ID()
	f, err := parent.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer parent.Remove(tmp)
	defer f.Close()
	if err = write(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = securefs.RenameNew(parent, tmp, dst); err != nil {
		return err
	}
	if securefs.SyncDir(parent, ".") != nil {
		return fault.Applied("archive published but directory sync failed", dst)
	}
	return nil
}
