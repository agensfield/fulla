package store

import (
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agensfield/fulla/internal/config"
	"github.com/agensfield/fulla/internal/fault"
)

type Vault struct {
	ID        string
	NoHistory bool
	Revisions map[string]*Revision
	audience  []string // local snapshot at creation, never taken from an inventory
	heads     map[string][]*Revision
	names     map[string]int
	prefixes  map[string]int
}
type Revision struct {
	Audience    []string `json:",omitempty"`
	Retained    bool     `json:"retained,omitempty"` // inventory-only marker for locally retained history
	Entry       string
	ID          string
	Parents     []string
	Device      string
	Time        time.Time
	Name        string
	Deleted     bool
	Description string
	Service     string
	Tags        []string
	Fields      map[string]string // field name -> local ciphertext ID
	Env         map[string]string // destination -> field
}

func NewVault(noHistory bool) *Vault {
	return &Vault{ID: ID(), NoHistory: noHistory, Revisions: map[string]*Revision{}, heads: map[string][]*Revision{}}
}
func (s *Store) CreateVault(name string, noHistory bool) error {
	if !validLabel(name) {
		return fault.Usage("invalid vault name")
	}
	if s.Vaults[name] != nil {
		return fault.New("vault.exists", "vault exists")
	}
	s.Vaults[name] = NewVault(noHistory)
	return nil
}
func validLabel(s string) bool {
	return len(s) > 0 && len(s) <= 128 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") == "" && s != "." && s != ".."
}
func clean(s string) bool {
	return utf8.ValidString(s) && len(s) <= 4096 && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}
func ValidName(name string) bool {
	if name == "" || !clean(name) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
func (r *Revision) Validate() error {
	bad := fault.New("entry.invalid", "invalid name, field, mapping or metadata")
	if !ValidName(r.Name) || !clean(r.Service) || !clean(r.Description) || (r.Deleted != (len(r.Fields) == 0)) {
		return bad
	}
	for _, t := range r.Tags {
		if !clean(t) {
			return bad
		}
	}
	for f, id := range r.Fields {
		if !validLabel(f) || !validID(id) {
			return bad
		}
	}
	for k, f := range r.Env {
		if !config.EnvName(k) || r.Fields[f] == "" {
			return bad
		}
	}
	return nil
}

// A head has no descendant in this catalog. Keep concurrent heads until a
// resolution explicitly names all of them. Never infer ordering from time.
func (v *Vault) Index() error {
	children := map[string]int{}
	var queue []string
	bad := fault.New("catalog.invalid", "invalid revision ancestry")
	for id, r := range v.Revisions {
		if r == nil || !validID(id) || id != r.ID || !validID(r.Entry) || !validID(r.Device) {
			return bad
		}
		for _, p := range r.Parents {
			if prev := v.Revisions[p]; prev == nil || prev.Entry != r.Entry || p == id {
				return bad
			}
			children[p]++
		}
	}
	v.heads = map[string][]*Revision{}
	v.names, v.prefixes = nil, nil
	for id, r := range v.Revisions {
		if children[id] == 0 {
			queue = append(queue, id)
			if err := r.Validate(); err != nil {
				return err
			}
			v.heads[r.Entry] = append(v.heads[r.Entry], r)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, p := range v.Revisions[queue[i]].Parents {
			children[p]--
			if children[p] == 0 {
				queue = append(queue, p)
			}
		}
	}
	if len(queue) != len(v.Revisions) {
		return bad
	}
	return nil
}
func (v *Vault) Expected(entry string) string {
	ids := []string{}
	for _, head := range v.heads[entry] {
		ids = append(ids, head.ID)
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}
func (v *Vault) Heads(deleted bool) []*Revision {
	list := []*Revision{}
	for _, rs := range v.heads {
		for _, r := range rs {
			if !r.Deleted || deleted || len(rs) > 1 {
				list = append(list, r)
			}
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Name == b.Name {
			return a.ID < b.ID
		}
		return a.Name < b.Name
	})
	return list
}
func (v *Vault) Conflict(r *Revision) bool {
	if len(v.heads[r.Entry]) > 1 {
		return true
	}
	if r.Deleted || !v.IsHead(r) {
		return false
	}
	if v.names == nil {
		v.names = make(map[string]int, len(v.heads))
		for _, rs := range v.heads {
			for _, head := range rs {
				if !head.Deleted {
					v.names[head.Name]++
				}
			}
		}
	}
	return v.names[r.Name] > 1
}
func (v *Vault) Short(entry string) string {
	if v.prefixes == nil {
		v.prefixes = make(map[string]int, len(v.heads))
		for id := range v.heads {
			v.prefixes[id[:8]]++
		}
	}
	if v.prefixes[entry[:8]] == 1 {
		return "@" + entry[:8]
	}
	n := 8
	for other := range v.heads {
		if other != entry {
			for strings.HasPrefix(other, entry[:n]) {
				n++
			}
		}
	}
	return "@" + entry[:n]
}
func (v *Vault) Lookup(ref, revision string, deleted bool) (*Revision, error) {
	byID := strings.HasPrefix(ref, "@")
	if byID && len(ref) < 9 {
		return nil, fault.Usage("use at least eight ID characters")
	}
	// A reused name addresses the live credential. Deleted predecessors
	// remain available by permanent ID or explicit revision.
	if !byID && deleted && revision == "" {
		for _, rs := range v.heads {
			for _, r := range rs {
				if !r.Deleted && r.Name == ref {
					deleted = false
					break
				}
			}
		}
	}
	var found *Revision
	for id, rs := range v.heads {
		for _, r := range rs {
			match := r.Name == ref && (!r.Deleted || deleted || len(rs) > 1)
			if byID {
				match = strings.HasPrefix(id, ref[1:])
			}
			if !match {
				continue
			}
			if !byID && revision != "" && deleted {
				matches := false
				for rid, version := range v.Revisions {
					if version.Entry == id && strings.HasPrefix(rid, revision) {
						matches = true
						break
					}
				}
				if !matches {
					continue
				}
			}
			if found != nil && found.Entry != id {
				return nil, fault.New("entry.ambiguous", "use a longer or explicit entry ID")
			}
			found = r
		}
	}
	if found == nil {
		return nil, fault.New("entry.not_found", "entry not found")
	}
	if revision != "" {
		var chosen *Revision
		for id, r := range v.Revisions {
			if r.Entry == found.Entry && strings.HasPrefix(id, revision) {
				if chosen != nil {
					return nil, fault.New("revision.ambiguous", "use a longer revision")
				}
				chosen = r
			}
		}
		if chosen == nil {
			return nil, fault.New("revision.not_found", "unknown revision")
		}
		found = chosen
	} else if len(v.heads[found.Entry]) > 1 {
		problem := fault.New("entry.conflict", "pin @ENTRY~REVISION or use resolve after history list")
		problem.Details["heads"] = v.Expected(found.Entry)
		return nil, problem
	}
	if found.Deleted && !deleted {
		return nil, fault.New("entry.not_found", "entry has been removed")
	}
	return found, nil
}

// An explicit @entry~revision reference pins one credential in a larger request.
func (v *Vault) Use(ref, revision string) (*Revision, error) {
	if strings.HasPrefix(ref, "@") && strings.Contains(ref, "~") {
		if revision != "" {
			return nil, fault.Usage("select a revision only once")
		}
		ref, revision, _ = strings.Cut(ref, "~")
		if revision == "" {
			return nil, fault.Usage("missing revision")
		}
	}
	r, err := v.Lookup(ref, revision, false)
	if err == nil && revision == "" && v.Conflict(r) {
		return nil, fault.New("entry.ambiguous", "same name on different entries; move or remove by ID")
	}
	return r, err
}
func (v *Vault) Select(ref, rev string) (*Revision, string, error) {
	name, field, has := strings.Cut(ref, "::")
	r, err := v.Use(name, rev)
	if err != nil {
		return nil, "", err
	}
	if len(r.Fields) == 0 {
		return nil, "", fault.New("history.unavailable", "historical values not retained")
	}
	if !has {
		if len(r.Fields) != 1 {
			return nil, "", fault.Usage("select a field using entry::field")
		}
		for f := range r.Fields {
			field = f
		}
	}
	if r.Fields[field] == "" {
		return nil, "", fault.New("field.not_found", "field is unavailable")
	}
	return r, field, nil
}

func (v *Vault) History(entry string) []*Revision {
	out := []*Revision{}
	for _, r := range v.Revisions {
		if r.Entry == entry {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}
func (v *Vault) Available(name, except string) error {
	if !ValidName(name) {
		return fault.Usage("invalid entry name")
	}
	for _, rs := range v.heads {
		for _, r := range rs {
			if r.Entry != except && !r.Deleted && r.Name == name {
				return fault.New("entry.exists", "entry name already in use")
			}
		}
	}
	return nil
}
func Fork(original *Revision) *Revision {
	if original == nil {
		return &Revision{Entry: ID(), Fields: map[string]string{}, Env: map[string]string{}}
	}
	r := *original
	r.Fields = maps.Clone(original.Fields)
	r.Env = maps.Clone(original.Env)
	if r.Env == nil {
		r.Env = map[string]string{}
	}
	return &r
}

// Append is private to one invocation's snapshot until Store.Commit.
func (v *Vault) Append(r *Revision, device string) error {
	if r.Deleted {
		r.Fields = nil
		r.Env = nil
	}
	if err := r.Validate(); err != nil {
		return err
	}
	if !r.Deleted {
		if err := v.Available(r.Name, r.Entry); err != nil {
			return err
		}
	}
	r.ID = ID()
	r.Device = device
	r.Audience = v.audience
	r.Time = time.Now().UTC()
	r.Parents = nil
	for _, prev := range v.heads[r.Entry] {
		r.Parents = append(r.Parents, prev.ID)
	}
	slices.Sort(r.Parents)
	v.Revisions[r.ID] = r
	v.heads[r.Entry] = []*Revision{r}
	v.names, v.prefixes = nil, nil
	return nil
}

func (v *Vault) Versions(ref string) ([]*Revision, error) {
	var entry string
	for _, r := range v.Revisions {
		match := r.Name == ref
		if strings.HasPrefix(ref, "@") {
			match = len(ref) >= 9 && strings.HasPrefix(r.Entry, ref[1:])
		}
		if match {
			if entry != "" && entry != r.Entry {
				return nil, fault.New("entry.ambiguous", "use an entry ID")
			}
			entry = r.Entry
		}
	}
	if entry == "" {
		return nil, fault.New("entry.not_found", "no history for that entry")
	}
	return v.History(entry), nil
}
func (v *Vault) IsHead(r *Revision) bool { return slices.Contains(v.heads[r.Entry], r) }
