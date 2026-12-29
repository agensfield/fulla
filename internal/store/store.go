// Package store publishes a single encrypted catalog over immutable age files.
package store

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/securefs"
	"golang.org/x/sys/unix"
)

const catalog = "catalog.age"
const alphabet = "0123456789abcdefghjkmnpqrstvwxyz"

func ID() string {
	var b [16]byte
	rand.Read(b[:])
	return base32.NewEncoding(alphabet).WithPadding(base32.NoPadding).EncodeToString(b[:])
}
func validID(id string) bool { return len(id) == 26 && strings.Trim(id, alphabet) == "" }

type Catalog struct {
	Signing ed25519.PrivateKey
	Groups  map[string]*Group
	Version int
	Device  string
	Vaults  map[string]*Vault
}
type Store struct {
	*Catalog
	Dir        string
	Key        *age.X25519Identity
	root       *os.Root
	base       [32]byte
	pending    map[string][]byte
	Transition bool
}

func (s *Store) Close() { s.root.Close() }

func (s *Store) Vault(name string) (*Vault, error) {
	v := s.Vaults[name]
	if v == nil {
		return nil, fault.New("vault.not_found", "unknown vault")
	}
	return v, nil
}

func Open(dir string) (*Store, error) {
	r, err := securefs.Open(dir)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return nil, fault.New("store.permission_denied", "check store ownership and access")
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fault.New("store.uninitialized", "run fulla init to create a store")
		}
		return nil, fault.New("store.unsafe", "check store path, ownership and permissions")
	}
	s := &Store{Dir: dir, root: r, pending: make(map[string][]byte)}
	if err = s.load(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) load() error {
	b, err := securefs.Read(s.root, "identity", 4096)
	if err != nil {
		return fault.New("store.uninitialized", "missing or unsafe Fulla identity; use migrate for a pa store")
	}
	defer clear(b)
	keys := strings.Fields(string(b))
	if len(keys) < 1 || len(keys) > 2 {
		return fault.New("identity.invalid", "expected local age identity")
	}
	s.Transition = len(keys) == 2
	data, err := securefs.Read(s.root, catalog, crypt.MaxEntryBytes+1<<20)
	if err != nil {
		return fault.New("store.invalid", "missing or unsafe catalog")
	}
	s.base = sha256.Sum256(data)
	var plain []byte
	for _, raw := range keys {
		s.Key, err = age.ParseX25519Identity(raw)
		if err != nil {
			return fault.New("identity.invalid", "invalid local identity")
		}
		plain, err = crypt.Decrypt(data, []age.Identity{s.Key})
		if err == nil {
			break
		}
	}
	if err != nil {
		return err
	}
	defer clear(plain)
	if json.Unmarshal(plain, &s.Catalog) != nil || s.Catalog == nil || (s.Version != 1 && s.Version != 2) || len(s.Signing) != ed25519.PrivateKeySize || s.Groups == nil || s.Vaults["default"] == nil || !validID(s.Device) {
		return fault.New("catalog.unsupported", "invalid or unsupported catalog")
	}
	for name, g := range s.Groups {
		v := s.Vaults[name]
		if g == nil || g.Routes == nil || v == nil || v.ID != g.Roster.Vault {
			return fault.New("vault.invalid", "invalid local group")
		}
		previous := lineage{}
		active, err := g.Roster.evaluate(previous)
		if err != nil {
			return err
		}
		for fp := range active {
			v.audience = append(v.audience, previous.principal(fp))
		}
		slices.Sort(v.audience)
	}
	for name, v := range s.Vaults {
		if !validLabel(name) || v == nil || !validID(v.ID) || v.Revisions == nil {
			return fault.New("vault.invalid", "invalid vault")
		}
		if err := v.Index(); err != nil {
			return err
		}
	}
	return nil
}

func New() (*Store, error) {
	key, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, err
	}
	_, signing, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	return &Store{Key: key, pending: make(map[string][]byte), Catalog: &Catalog{Version: 2, Signing: signing, Groups: map[string]*Group{}, Device: ID(), Vaults: map[string]*Vault{"default": NewVault(false)}}}, nil
}

// Create also stages a full restore. No usable store exists until the rename.
func Create(dir string, build func(*Store) error) error {
	dst, err := securefs.Canonical(dir, true)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		return fault.New("store.exists", "choose a new store directory")
	}
	parent := filepath.Dir(dst)
	if err = os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer root.Close()
	stage := ".fulla-" + ID()
	if err = root.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer root.RemoveAll(stage)
	r, err := root.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer r.Close()
	s, err := New()
	if err != nil {
		return err
	}
	s.root = r
	s.Dir = dst
	if err = securefs.WriteNew(r, "identity", []byte(s.Key.String()+"\n")); err != nil {
		return err
	}
	if build != nil {
		if err = build(s); err != nil {
			return err
		}
	}
	data, err := s.encode()
	if err != nil {
		return err
	}
	if err = s.flush(); err != nil {
		return err
	}
	if err = securefs.WriteNew(r, catalog, data); err != nil {
		return err
	}
	if err = securefs.RenameNew(root, stage, filepath.Base(dst)); err != nil {
		return err
	}
	if securefs.SyncDir(root, ".") != nil {
		return fault.Applied("store published but directory sync failed", s.Device)
	}
	return nil
}

func (s *Store) encode() ([]byte, error) {
	// Version 1 has no history audience. Keep those past values opt-in.
	s.Version = 2
	data, err := json.Marshal(s.Catalog)
	if err != nil {
		return nil, err
	}
	if len(data) > crypt.MaxEntryBytes {
		return nil, fault.New("catalog.limit", "catalog exceeds supported size")
	}
	return crypt.Encrypt(data, []age.Recipient{s.Key.Recipient()})
}

// Keep new ciphertext in memory until the entire request has validated.
// Files orphaned by interruption are unreachable from the old catalog.
func (s *Store) Put(value []byte) (string, error) {
	if len(value) > crypt.MaxEntryBytes {
		return "", fault.New("entry.too_large", "field exceeds limit")
	}
	b, err := crypt.Encrypt(value, []age.Recipient{s.Key.Recipient()})
	if err != nil {
		return "", err
	}
	id := ID()
	s.pending[id] = b
	return id, nil
}
func (s *Store) Value(id string) ([]byte, error) {
	if !validID(id) {
		return nil, fault.New("entry.unavailable", "historical field is unavailable")
	}
	b := s.pending[id]
	if b == nil {
		var err error
		b, err = securefs.Read(s.root, id+".age", crypt.MaxEntryBytes+1<<20)
		if err != nil {
			return nil, fault.New("entry.unreadable", "missing or unsafe field ciphertext")
		}
	}
	return crypt.Decrypt(b, []age.Identity{s.Key})
}
func (s *Store) flush() error {
	if len(s.pending) == 0 {
		return nil
	}
	for id, data := range s.pending {
		if err := securefs.Stage(s.root, id+".age", data); err != nil {
			return err
		}
	}
	return securefs.SyncDir(s.root, ".")
}

// Optimistic readers never hold a lock across input, SSH or a child process.
// Writers recheck the encrypted snapshot under a crash-released directory lock.
func (s *Store) Commit() error {
	return s.commit(nil, nil)
}

// Replay only disjoint edits. Their exact input has already been read and
// encrypted once. A concurrent edit of the same entry requires a new decision.
func (s *Store) CommitEntries(v *Vault, edits []*Revision) error {
	return s.commit(nil, func() error {
		old := s.Key.Recipient().String()
		if err := s.load(); err != nil {
			return err
		}
		if s.Key.Recipient().String() != old {
			return changed()
		}
		for _, current := range s.Vaults {
			if current.ID != v.ID {
				continue
			}
			for _, r := range edits {
				var parents []string
				for _, head := range current.heads[r.Entry] {
					parents = append(parents, head.ID)
				}
				slices.Sort(parents)
				if !slices.Equal(parents, r.Parents) {
					return changed()
				}
				if !r.Deleted {
					if err := current.Available(r.Name, r.Entry); err != nil {
						return err
					}
				}
				r.Audience = current.audience
				current.Revisions[r.ID] = r
				current.heads[r.Entry] = []*Revision{r}
				current.names, current.prefixes = nil, nil
			}
			return nil
		}
		return changed()
	})
}
func changed() error { return fault.New("store.changed", "store changed; re-read before retrying") }
func (s *Store) commit(previous *age.X25519Identity, reload func() error) error {

	dir, err := s.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		err = unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if errors.Is(err, unix.EWOULDBLOCK) && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if errors.Is(err, unix.EWOULDBLOCK) {
			return fault.New("store.locked", "another writer is publishing; retry")
		}
		return fault.New("store.lock_failed", "cannot lock store directory")
	}
	current, err := securefs.Read(s.root, catalog, crypt.MaxEntryBytes+1<<20)
	if err != nil {
		return err
	}
	if sha256.Sum256(current) != s.base {
		if reload == nil {
			return changed()
		}
		// Decode into a fresh catalog so missing map keys never survive reload.
		s.Catalog = nil
		if err = reload(); err != nil {
			return err
		}
	}
	obsolete := s.dropHistory()
	data, err := s.encode()
	if err != nil {
		return err
	}
	if err = s.flush(); err != nil {
		return err
	}
	if previous != nil {
		// Both old and new catalogs remain readable across the single commit point.
		if err = securefs.Replace(s.root, "identity", []byte(previous.String()+"\n"+s.Key.String()+"\n")); err != nil {
			return err
		}
	}
	published, err := securefs.ReplacePublished(s.root, catalog, data)
	if published {
		s.base = sha256.Sum256(data)
		clear(s.pending)
		if err != nil {
			return fault.Applied("catalog published but directory sync failed", s.Device)
		}
	}
	if !published {
		return err
	}
	if previous != nil || s.Transition {
		// Leave both keys available until obsolete objects are gone. A retry
		// can recover the set from the active catalog after a crash.
		if err = s.cleanRotation(); err != nil {
			return fault.Applied("identity cleanup pending; run identity finalize", s.Device)
		}
		if err = securefs.Replace(s.root, "identity", []byte(s.Key.String()+"\n")); err != nil {
			return fault.Applied("active catalog verified; identity cleanup pending", s.Device)
		}
		s.Transition = false
		return nil
	}
	for id := range obsolete {
		if err := s.root.Remove(id + ".age"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fault.Applied("catalog published but retired value cleanup failed", s.Device)
		}
	}
	return err
}

// Retain ancestry, never historical payloads, in a no-history vault.
// Only unlink objects known to have been superseded by this transaction.
func (s *Store) dropHistory() map[string]bool {
	obsolete := map[string]bool{}
	for _, v := range s.Vaults {
		if !v.NoHistory {
			continue
		}
		for _, r := range v.Revisions {
			if v.IsHead(r) {
				continue
			}
			for _, id := range r.Fields {
				obsolete[id] = true
			}
			*r = *r.link()
		}
	}
	if len(obsolete) > 0 {
		for _, v := range s.Vaults {
			for _, r := range v.Revisions {
				for _, id := range r.Fields {
					delete(obsolete, id)
				}
			}
		}
		for id := range obsolete {
			delete(s.pending, id)
		}
	}
	return obsolete
}

// CheckFiles is intentionally reserved for doctor. Ordinary reads never
// walk unrelated entries or historical ciphertext.
func (s *Store) CheckFiles() error {
	if securefs.ValidateTree(s.root) != nil {
		return fault.New("store.unsafe", "check store paths, modes and ownership")
	}
	for _, v := range s.Vaults {
		for _, r := range v.Revisions {
			for _, id := range r.Fields {
				if !validID(id) {
					return fault.New("catalog.invalid", "invalid field reference")
				}
				info, err := s.root.Lstat(id + ".age")
				if err != nil || !info.Mode().IsRegular() {
					return fault.New("entry.unreadable", "missing ciphertext")
				}
			}
		}
	}
	return nil
}
