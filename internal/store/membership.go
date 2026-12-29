package store

import (
	"crypto/ed25519"
	"encoding/json"
	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
	"maps"
	"slices"
	"strings"
)

// Transport addresses are local preferences. Only signed membership decisions
// travel through relays. Signing keys stay inside the local encrypted catalog.
type Member struct {
	Recipient string `json:"recipient"`
	Verify    []byte `json:"verify"`
}

func (m Member) Fingerprint() string {
	b, _ := json.Marshal(m)
	return crypt.Fingerprint(string(b))
}
func (m Member) valid() bool {
	_, err := age.ParseX25519Recipient(m.Recipient)
	return err == nil && len(m.Verify) == ed25519.PublicKeySize
}
func (s *Store) Member() Member {
	return Member{s.Key.Recipient().String(), s.Signing.Public().(ed25519.PublicKey)}
}
func (s *Store) Fingerprint() string { return s.Member().Fingerprint() }

type Route struct {
	Config      string `json:"ssh_config,omitempty"`
	Host        string `json:"host"`
	Fingerprint string `json:"fingerprint"`
	Binary      string `json:"binary,omitempty"`
	Store       string `json:"store,omitempty"`
}
type Group struct {
	Roster Roster
	Routes map[string]Route
	Accept string
}
type Roster struct {
	Vault     string
	Founder   Member
	Decisions []Decision
}
type change struct {
	Vault   string
	By      string
	Subject Member
	Remove  bool
	Known   []string `json:",omitempty"`
}
type Decision struct {
	Change    change
	Signature []byte
}

func (c change) bytes() []byte { data, _ := json.Marshal(c); return data }
func (d Decision) key() string { return crypt.Fingerprint(string(d.Change.bytes())) }

func (s *Store) Group(name string) *Group {
	g := s.Groups[name]
	if g == nil {
		g = &Group{Roster: Roster{Vault: s.Vaults[name].ID, Founder: s.Member()}, Routes: map[string]Route{}}
		s.Groups[name] = g
	}
	return g
}
func (s *Store) Decide(g *Group, m Member, remove bool) error {
	active, err := g.Roster.Active()
	if err != nil {
		return err
	}
	fp := m.Fingerprint()
	if !m.valid() || fp == s.Fingerprint() || !active[s.Fingerprint()].valid() {
		return fault.New("peer.unauthorized", "invalid membership change")
	}
	if active[fp].valid() != remove {
		if remove {
			return fault.New("peer.not_found", "member is not active")
		}
		return nil
	}
	c := change{Vault: g.Roster.Vault, By: s.Fingerprint(), Subject: m, Remove: remove}
	if remove {
		for _, d := range g.Roster.Decisions {
			c.Known = append(c.Known, d.key())
		}
		slices.Sort(c.Known)
	}
	g.Roster.Decisions = append(g.Roster.Decisions, Decision{c, ed25519.Sign(s.Signing, c.bytes())})
	active, err = g.Roster.Active()
	if err != nil {
		return err
	}
	if active[fp].valid() == remove {
		return fault.New("peer.revoked", "a removed device must rejoin with a new identity")
	}
	return nil
}

// Decisions follow their authors' introductions. Removal permanently retires
// an identity. Authority granted by a retired device survives only when
// already known to the remover. Disputed grants require a new active sponsor.
func (r Roster) Active() (map[string]Member, error) {
	bad := fault.New("peer.invalid", "invalid vault membership proof")
	if !validID(r.Vault) || !r.Founder.valid() {
		return nil, bad
	}
	members := map[string]Member{r.Founder.Fingerprint(): r.Founder}
	revoked := map[string][]change{}
	for _, d := range r.Decisions {
		c := d.Change
		issuer, ok := members[c.By]
		if !ok || c.Vault != r.Vault || !c.Subject.valid() || !ed25519.Verify(issuer.Verify, c.bytes(), d.Signature) {
			return nil, bad
		}
		fp := c.Subject.Fingerprint()
		if c.Remove {
			revoked[fp] = append(revoked[fp], c)
		} else {
			members[fp] = c.Subject
		}
	}
	allowed := map[string]bool{r.Founder.Fingerprint(): true}
	for _, d := range r.Decisions {
		c := d.Change
		if c.Remove || !allowed[c.By] {
			continue
		}
		valid := true
		for _, rem := range revoked[c.By] {
			if !slices.Contains(rem.Known, d.key()) {
				valid = false
			}
		}
		if valid {
			allowed[c.Subject.Fingerprint()] = true
		}
	}
	maps.DeleteFunc(members, func(k string, m Member) bool { return !allowed[k] || len(revoked[k]) > 0 })
	return members, nil
}
func (r *Roster) Merge(other Roster) error {
	if r.Vault != other.Vault || r.Founder.Fingerprint() != other.Founder.Fingerprint() {
		return fault.New("peer.vault_mismatch", "different vault identity")
	}
	seen := map[string]bool{}
	for _, d := range r.Decisions {
		seen[d.key()] = true
	}
	for _, d := range other.Decisions {
		if !seen[d.key()] {
			r.Decisions = append(r.Decisions, d)
			seen[d.key()] = true
		}
	}
	_, err := r.Active()
	return err
}

func (g *Group) Address(name string) (string, error) {
	if route, ok := g.Routes[name]; ok {
		return route.Fingerprint, nil
	}
	if strings.HasPrefix(name, "SHA256:") {
		return name, nil
	}
	return "", fault.New("peer.not_found", "use a peer alias or full fingerprint")
}
