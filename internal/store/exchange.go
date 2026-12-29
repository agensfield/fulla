package store

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"

	"io"
	"maps"
	"slices"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
)

type channel struct {
	in  io.Reader
	out io.Writer
}

func (c channel) send(msg any) error {
	b, e := json.Marshal(msg)
	if e != nil {
		return e
	}
	if len(b) > crypt.MaxEntryBytes {
		return fault.New("sync.limit", "metadata exceeds exchange limit")
	}
	return writeBlock(c.out, b)
}
func (c channel) recv(dst any) error {
	b, e := readLimitedBlock(c.in, crypt.MaxEntryBytes+1<<20)
	var problem struct{ Failure string }
	if len(b) > 0 && b[0] == '{' && json.Unmarshal(b, &problem) == nil && problem.Failure != "" {
		switch problem.Failure {
		case "peer.trust_mismatch", "peer.unauthorized", "peer.invalid", "peer.vault_mismatch":
			return untrusted()
		case "store.locked", "store.changed":
			return fault.New("sync.busy", "remote changed during exchange; retry")
		case "peer.disputed_removal":
			return fault.New("peer.disputed_removal", "incompatible membership decisions; review peers")
		default:
			return fault.New("sync.remote_failed", "remote could not complete the exchange; check remote doctor")
		}
	}
	if e != nil || json.Unmarshal(b, dst) != nil {
		return fault.New("sync.interrupted", "peer closed the session or sent an invalid message")
	}
	return nil
}

type greeting struct {
	Protocol             string
	Vault                string
	From                 Member
	Expected             string
	Nonce                string
	Enroll, Dry, History bool
}
type handshake struct {
	Request   greeting
	To        Member
	Challenge []byte
}
type proof struct{ Challenge, Signature []byte }

func transcript(h handshake, role, nonce string) []byte {
	b, _ := json.Marshal(h)
	return append(b, []byte("/"+role+"/"+nonce)...)
}
func challenge(m Member) (string, []byte, error) {
	pub, e := age.ParseX25519Recipient(m.Recipient)
	if e != nil {
		return "", nil, untrusted()
	}
	nonce := ID()
	data, e := crypt.Encrypt([]byte(nonce), []age.Recipient{pub})
	return nonce, data, e
}
func (s *Store) answer(h handshake, challenge []byte, role string) ([]byte, error) {
	plain, e := crypt.Decrypt(challenge, []age.Identity{s.Key})
	if e != nil || !validID(string(plain)) {
		return nil, untrusted()
	}
	return ed25519.Sign(s.Signing, transcript(h, role, string(plain))), nil
}
func untrusted() error {
	return fault.New("peer.trust_mismatch", "verify both fingerprints and vault membership")
}
func check(g *Group, local, remote string) error {
	members, e := g.Roster.Active()
	if e != nil {
		return e
	}
	if !members[local].valid() || !members[remote].valid() || local == remote {
		return untrusted()
	}
	return nil
}

type receipt struct {
	OK     bool
	Remote bool
}
type Exchange struct {
	Peer      string   `json:"peer"`
	Dry       bool     `json:"dry_run"`
	Push      []Change `json:"push"`
	Pull      []Change `json:"pull"`
	Conflicts []string `json:"conflicts"`
	Local     bool     `json:"local_applied"`
	Remote    bool     `json:"remote_applied"`
	Uncertain bool     `json:"remote_uncertain"`
}
type Change struct {
	Action   string `json:"action"`
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

// Serve handles a single authenticated stdio session inside an SSH connection.
func (s *Store) Serve(in io.Reader, out io.Writer) (err error) {
	defer func() {
		if err != nil {
			code := "sync.remote_failed"
			var problem *fault.Error
			if errors.As(err, &problem) {
				code = problem.Code
			}
			_ = (channel{out: out}).send(struct{ Failure string }{code})
		}
	}()
	c := channel{in, out}
	var req greeting
	if e := c.recv(&req); e != nil {
		return e
	}
	if req.Protocol != "fulla/1" || !req.From.valid() || req.Expected != s.Fingerprint() || !validID(req.Nonce) {
		return untrusted()
	}
	v, e := s.Vault(req.Vault)
	if e != nil {
		return e
	}
	g := s.Group(req.Vault)
	fp := req.From.Fingerprint()
	joining := req.Enroll && g.Accept == fp && len(v.Revisions) == 0 && len(g.Roster.Decisions) == 0
	members, e := g.Roster.Active()
	if e != nil || !members[s.Fingerprint()].valid() {
		return untrusted()
	}
	nonce, sealed, e := challenge(req.From)
	if e != nil {
		return e
	}
	h := handshake{req, s.Member(), sealed}
	if e = c.send(h); e != nil {
		return e
	}
	var p proof
	if e = c.recv(&p); e != nil {
		return e
	}
	if !ed25519.Verify(req.From.Verify, transcript(h, "client", nonce), p.Signature) {
		return untrusted()
	}
	sig, e := s.answer(h, p.Challenge, "server")
	if e != nil {
		return e
	}
	if e = c.send(sig); e != nil {
		return e
	}
	var offered Roster
	if e = c.recv(&offered); e != nil {
		return e
	}
	before := len(g.Roster.Decisions)
	if joining {
		g.Roster = offered
		v.ID = offered.Vault
	} else if e = g.Roster.Merge(offered); e != nil {
		return e
	}
	if e = check(g, s.Fingerprint(), fp); e != nil {
		return e
	}
	accepted := g.Accept == fp
	if accepted {
		g.approve(fp)
		g.Accept = ""
	} else if g.Roster.replacement(fp) && !slices.Contains(g.Approved, fp) {
		return untrusted()
	}
	if e = c.send(g.Roster); e != nil {
		return e
	}
	changed := joining || accepted || before != len(g.Roster.Decisions)
	if !req.Enroll {
		var theirs *Vault
		if e = c.recv(&theirs); e != nil {
			return e
		}
		if e = c.send(v.inventory(false)); e != nil {
			return e
		}
		merged, plan, e := reconcile(v, theirs, false, req.History)
		if e != nil {
			return e
		}
		if req.Dry {
			return c.send(receipt{OK: true})
		}
		if e = s.receiveValues(c, merged, plan.Pull); e != nil {
			return e
		}
		if e = s.sendValues(c, v, plan.Push, req.From); e != nil {
			return e
		}
		changed = changed || len(plan.Pull) > 0 || len(merged.Revisions) != len(v.Revisions)
		s.Vaults[req.Vault] = merged
	}
	var ready bool
	if e = c.recv(&ready); e != nil || !ready {
		return untrusted()
	}
	if changed {
		if e = s.Commit(); e != nil {
			return e
		}
	}
	return c.send(receipt{OK: true, Remote: changed})
}

// ExchangeWith works with one outgoing route. Either endpoint can have
// pending edits. No lock spans a network read.
func (s *Store) ExchangeWith(in io.Reader, out io.Writer, vault, alias string, route Route, enroll, dry, history bool) (result Exchange, err error) {
	c := channel{in, out}
	v := s.Vaults[vault]
	g := s.Group(vault)
	fp := route.Fingerprint
	if !enroll {
		if e := check(g, s.Fingerprint(), fp); e != nil {
			return result, e
		}
	}
	req := greeting{"fulla/1", vault, s.Member(), fp, ID(), enroll, dry, history}
	if e := c.send(req); e != nil {
		return result, e
	}
	var h handshake
	if e := c.recv(&h); e != nil {
		return result, e
	}
	if !h.To.valid() || h.To.Fingerprint() != fp {
		return result, untrusted()
	}
	h.Request = req
	sig, e := s.answer(h, h.Challenge, "client")
	if e != nil {
		return result, e
	}
	nonce, sealed, e := challenge(h.To)
	if e != nil {
		return result, e
	}
	if e = c.send(proof{sealed, sig}); e != nil {
		return result, e
	}
	if e = c.recv(&sig); e != nil || !ed25519.Verify(h.To.Verify, transcript(h, "server", nonce), sig) {
		return result, untrusted()
	}
	before := len(g.Roster.Decisions)
	old, known := g.Routes[alias]
	repin := enroll && known && old.Fingerprint != fp
	if enroll && !repin {
		if e = s.Decide(g, h.To, false); e != nil {
			return result, e
		}
	}
	if e = c.send(g.Roster); e != nil {
		return result, e
	}
	var other Roster
	if e = c.recv(&other); e != nil {
		return result, e
	}
	if e = g.Roster.Merge(other); e != nil {
		return result, e
	}
	if e = check(g, s.Fingerprint(), fp); e != nil {
		return result, e
	}
	if repin {
		active, _ := g.Roster.Active()
		if active[old.Fingerprint].valid() {
			return result, untrusted()
		}
	}
	if enroll {
		g.approve(fp)
		g.Routes[alias] = route
	}
	changed := enroll || before != len(g.Roster.Decisions)
	if !enroll {
		if e = c.send(v.inventory(history)); e != nil {
			return result, e
		}
		var theirs *Vault
		if e = c.recv(&theirs); e != nil {
			return result, e
		}
		var merged *Vault
		merged, result, e = reconcile(v, theirs, history, false)
		if e != nil {
			return result, e
		}
		changed = changed || len(merged.Revisions) != len(v.Revisions)
		if !dry {
			if e = s.sendValues(c, v, result.Push, h.To); e != nil {
				return result, e
			}
			if e = s.receiveValues(c, merged, result.Pull); e != nil {
				return result, e
			}
			s.Vaults[vault] = merged
		}
	}
	result.Peer = alias
	result.Dry = dry
	if !dry {
		result.Uncertain = true
		if e = c.send(true); e != nil {
			return result, partial(result)
		}
	}
	var ack receipt
	if e = c.recv(&ack); e != nil || !ack.OK {
		var why *fault.Error
		if errors.As(e, &why) && why.Code == "sync.busy" {
			result.Uncertain = false
			return result, e
		}
		if !dry {
			return result, partial(result)
		}
		return result, untrusted()
	}
	result.Remote = ack.Remote
	result.Uncertain = false
	if !enroll && !dry {
		n := len(s.Vaults[vault].Revisions) + len(g.Roster.Decisions)
		if n != route.Acknowledged {
			route.Acknowledged = n
			g.Routes[alias] = route
			changed = true
		}
	}
	if changed && !dry {
		if e = s.Commit(); e != nil {
			if result.Remote {
				return result, partial(result)
			}
			return result, e
		}
		result.Local = true
	}
	return result, nil
}
func partial(result Exchange) error {
	e := fault.New("sync.partial", "peer may have applied changes; retry sync")
	e.Status = 3
	e.Details["state"] = result
	return e
}

// Send only causal links for prior versions unless the sender explicitly
// opts in. The empty field map tells the other side it cannot request a value.
func (v *Vault) inventory(history bool) *Vault {
	out := *v
	out.Revisions = maps.Clone(v.Revisions)
	for id, r := range out.Revisions {
		if !v.IsHead(r) && !history {
			out.Revisions[id] = &Revision{ID: id, Entry: r.Entry, Device: r.Device, Parents: r.Parents, Deleted: r.Deleted, Retained: len(r.Fields) > 0 || (r.Deleted && r.Name != "")}
		}
	}
	return &out
}
func hasHistory(r *Revision) bool {
	return r != nil && (r.Retained || len(r.Fields) > 0 || r.Deleted && r.Name != "")
}
func reconcile(local, remote *Vault, sendHistory, receiveHistory bool) (*Vault, Exchange, error) {
	result := Exchange{Push: []Change{}, Pull: []Change{}, Conflicts: []string{}}
	if remote == nil || local.ID != remote.ID || remote.Index() != nil {
		return nil, result, untrusted()
	}
	merged := *local
	merged.Revisions = maps.Clone(local.Revisions)
	for id, r := range remote.Revisions {
		if prior := local.Revisions[id]; prior != nil {
			if prior.Entry != r.Entry || !slices.Equal(prior.Parents, r.Parents) {
				return nil, result, untrusted()
			}
			continue
		}
		copy := Fork(r)
		merged.Revisions[id] = copy
	}
	if err := merged.Index(); err != nil {
		return nil, result, err
	}
	for _, r := range merged.Heads(true) {
		if merged.Conflict(r) {
			result.Conflicts = append(result.Conflicts, r.Name)
		}
		action := func(dst *Vault) Change {
			op := "add"
			if r.Deleted {
				op = "remove"
			} else if old := dst.heads[r.Entry]; len(old) > 0 {
				op = "update"
				if old[0].Name != r.Name {
					op = "rename"
				}
			}
			return Change{op, r.Name, r.ID}
		}
		if local.Revisions[r.ID] == nil {
			result.Pull = append(result.Pull, action(local))
		}
		if remote.Revisions[r.ID] == nil {
			result.Push = append(result.Push, action(remote))
		}
	}
	// Historical values travel only from the initiating machine and are
	// never accepted into a no-history vault. Compare availability separately
	// from ancestry so an existing sparse record can be filled later.
	for _, id := range slices.Sorted(maps.Keys(merged.Revisions)) {
		r := merged.Revisions[id]
		if merged.IsHead(r) {
			continue
		}
		ours, theirs := local.Revisions[id], remote.Revisions[id]
		if sendHistory && !remote.NoHistory && hasHistory(ours) && !hasHistory(theirs) {
			result.Push = append(result.Push, Change{"history", ours.Name, id})
		}
		if receiveHistory && !local.NoHistory && hasHistory(theirs) && !hasHistory(ours) {

			if err := theirs.Validate(); err != nil {
				return nil, result, err
			}
			merged.Revisions[id] = Fork(theirs)
			result.Pull = append(result.Pull, Change{"history", theirs.Name, id})
		} else if ours == nil {
			merged.Revisions[id] = &Revision{ID: id, Entry: r.Entry, Device: r.Device, Parents: r.Parents, Deleted: r.Deleted}
		}
	}
	return &merged, result, nil
}
func (s *Store) sendValues(c channel, v *Vault, changes []Change, m Member) error {
	pub, e := age.ParseX25519Recipient(m.Recipient)
	if e != nil {
		return untrusted()
	}
	for _, ch := range changes {
		r := v.Revisions[ch.Revision]
		for _, f := range slices.Sorted(maps.Keys(r.Fields)) {
			b, e := s.Value(r.Fields[f])
			if e != nil {
				return e
			}
			data, e := crypt.Encrypt(b, []age.Recipient{pub})
			clear(b)
			if e != nil {
				return e
			}
			if e = writeBlock(c.out, data); e != nil {
				return e
			}
		}
	}
	return nil
}
func (s *Store) receiveValues(c channel, v *Vault, changes []Change) error {
	for _, ch := range changes {
		r := v.Revisions[ch.Revision]
		for _, f := range slices.Sorted(maps.Keys(r.Fields)) {
			b, e := readLimitedBlock(c.in, crypt.MaxEntryBytes+1<<20)
			if e != nil {
				return e
			}
			value, e := crypt.Decrypt(b, []age.Identity{s.Key})
			if e != nil {
				return e
			}
			id, e := s.Put(value)
			clear(value)
			if e != nil {
				return e
			}
			r.Fields[f] = id
		}
	}
	return nil
}
