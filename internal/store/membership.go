package store

import (
	"crypto/ed25519"
	"encoding/json"
	"slices"
	"strings"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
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
	Acknowledged int    `json:"acknowledged"`
	Config       string `json:"ssh_config,omitempty"`
	Host         string `json:"host"`
	Fingerprint  string `json:"fingerprint"`
	Binary       string `json:"binary,omitempty"`
	Store        string `json:"store,omitempty"`
}
type Group struct {
	Roster   Roster
	Routes   map[string]Route
	Observed map[string]int `json:",omitempty"` // inbound peer already presented these changes
	Accept   string
	Approved []string // inbound replacement fingerprints independently confirmed here
}
type Roster struct {
	Vault     string
	Founder   Member
	Decisions []Decision
}
type change struct {
	Vault     string
	By        string
	Subject   Member
	Remove    bool
	Successor bool     `json:",omitempty"`
	Known     []string `json:",omitempty"`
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
	return s.decide(g, m, remove, false)
}
func (s *Store) decide(g *Group, m Member, remove, successor bool) error {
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
	c := change{Vault: g.Roster.Vault, By: s.Fingerprint(), Subject: m, Remove: remove, Successor: successor}
	if remove {
		for _, d := range g.Roster.Decisions {
			if d.Change.By == fp {
				c.Known = append(c.Known, d.key())
			}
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
	return r.evaluate(nil)
}

type lineage map[string]string

func (r Roster) evaluate(previous lineage) (map[string]Member, error) {
	bad := fault.New("peer.invalid", "invalid vault membership proof")
	if !validID(r.Vault) || !r.Founder.valid() {
		return nil, bad
	}
	members := map[string]Member{r.Founder.Fingerprint(): r.Founder}
	revoked := map[string][]change{}
	// Collect public keys first. The reachability pass, not arrival order,
	// decides which of those signers had authority.
	for _, d := range r.Decisions {
		c := d.Change
		if c.Vault != r.Vault || !c.Subject.valid() {
			return nil, bad
		}
		fp := c.Subject.Fingerprint()
		if c.Remove {
			revoked[fp] = append(revoked[fp], c)
		} else {
			members[fp] = c.Subject
		}
	}
	for _, d := range r.Decisions {
		c := d.Change
		signer, ok := members[c.By]
		if !ok || !ed25519.Verify(signer.Verify, c.bytes(), d.Signature) {
			return nil, bad
		}
	}
	authorized := func(d Decision) bool {
		for _, rem := range revoked[d.Change.By] {
			if !slices.Contains(rem.Known, d.key()) {
				return false
			}
		}
		return true
	}
	allowed := map[string]bool{r.Founder.Fingerprint(): true}
	for {
		count := len(allowed)
		for _, d := range r.Decisions {
			c := d.Change
			if !c.Remove && allowed[c.By] && authorized(d) {
				allowed[c.Subject.Fingerprint()] = true
			}
		}
		if len(allowed) == count {
			break
		}
	}
	// Use the same authorization as membership. A later independent grant
	// must never revive the history rights of a disputed successor.
	if previous != nil {
		for _, d := range r.Decisions {
			c := d.Change
			if !c.Successor || c.Remove || !allowed[c.By] || !authorized(d) {
				continue
			}
			fp := c.Subject.Fingerprint()
			for _, retire := range revoked[c.By] {
				if retire.By == fp {
					if prior, ok := previous[fp]; ok && prior != c.By {
						return nil, bad
					}
					previous[fp] = c.By
				}
			}
		}
	}
	// Retirements by established members stand even if they removed one
	// another offline. A disputed introduction cannot authorize a removal.
	for id := range members {
		if !allowed[id] {
			delete(members, id)
		}
	}
	for _, d := range r.Decisions {
		c := d.Change
		if c.Remove && allowed[c.By] {
			if c.By == c.Subject.Fingerprint() {
				return nil, bad
			}
			delete(members, c.Subject.Fingerprint())
		}
	}
	if len(members) == 0 {
		return nil, fault.New("peer.disputed_removal", "incompatible removals would empty vault membership")
	}
	return members, nil
}
func (r *Roster) Merge(other Roster) error {
	if r.Vault != other.Vault || r.Founder.Fingerprint() != other.Founder.Fingerprint() {
		return fault.New("peer.vault_mismatch", "different vault identity")
	}
	candidate := *r
	candidate.Decisions = slices.Clone(r.Decisions)
	seen := map[string]bool{}
	for _, d := range r.Decisions {
		seen[d.key()] = true
	}
	for _, d := range other.Decisions {
		if !seen[d.key()] {
			candidate.Decisions = append(candidate.Decisions, d)
			seen[d.key()] = true
		}
	}
	if _, err := candidate.Active(); err != nil {
		return err
	}
	*r = candidate
	return nil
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

// The local revision and membership sets only grow. This watermark measures
// outbound lag, never remote freshness while a peer is offline.
func (s *Store) Pending(name string) []string {
	g := s.Groups[name]
	out := []string{}
	if g == nil {
		return out
	}
	active, _ := g.Roster.Active()
	for alias, r := range g.Routes {
		if _, ok := active[r.Fingerprint]; !ok {
			continue
		}
		if r.Acknowledged < len(s.Vaults[name].Revisions)+len(g.Roster.Decisions) {
			out = append(out, alias)
		}
	}
	slices.Sort(out)
	return out
}

// A signed succession does not repin a local route or approve inbound use.
func (r Roster) replacement(fp string) bool {
	for _, d := range r.Decisions {
		if d.Change.Successor && d.Change.Subject.Fingerprint() == fp {
			return true
		}
	}
	return false
}
func (g *Group) approve(fp string) {
	if g.Roster.replacement(fp) && !slices.Contains(g.Approved, fp) {
		g.Approved = append(g.Approved, fp)
	}
}

// Follow signed key rotations. An unrelated new grant starts a new history
// boundary even if it reuses an SSH alias or machine name.
func (l lineage) principal(fp string) string {
	current := fp
	for range len(l) + 1 {
		prior, ok := l[current]
		if !ok {
			return current
		}
		current = prior
	}
	return fp
}

// Inbound-only machines cannot promise that a caller saved their reply.
// A later inventory showing the same changes is positive confirmation.
func (s *Store) Waiting(name string) []string {
	out := []string{}
	g := s.Groups[name]
	if g == nil {
		return out
	}
	members, _ := g.Roster.Active()
	delete(members, s.Fingerprint())
	for _, r := range g.Routes {
		delete(members, r.Fingerprint)
	}
	for fp := range members {
		if g.Observed[fp] < len(s.Vaults[name].Revisions)+len(g.Roster.Decisions) {
			out = append(out, fp)
		}
	}
	slices.Sort(out)
	return out
}
