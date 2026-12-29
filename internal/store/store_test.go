package store

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
)

func TestConcurrentPublication(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "store")
	if err = Create(dir, nil); err != nil {
		t.Fatal(err)
	}
	open := func() *Store {
		s, e := Open(dir)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(s.Close)
		return s
	}
	var writers []*Store
	for range 10 {
		writers = append(writers, open())
	}
	var group sync.WaitGroup
	for _, s := range writers {
		group.Go(func() {
			v := s.Vaults["default"]
			r := Fork(nil)
			r.Name = "item/" + r.Entry
			id, e := s.Put([]byte(r.Name))
			if e != nil {
				t.Error(e)
				return
			}
			r.Fields["value"] = id
			if e = v.Append(r, s.Device); e != nil {
				t.Error(e)
				return
			}
			if e = s.CommitEntries(v, []*Revision{r}); e != nil {
				t.Error(e)
			}
		})
	}
	group.Wait()
	a, b := open(), open()
	if len(a.Vaults["default"].Heads(false)) != 10 {
		t.Fatal("lost update")
	}
	edit := func(s *Store) error {
		v := s.Vaults["default"]
		r := Fork(v.Heads(false)[0])
		r.Description = "edit"
		if err := v.Append(r, s.Device); err != nil {
			return err
		}
		return s.CommitEntries(v, []*Revision{r})
	}
	if err = edit(a); err != nil {
		t.Fatal(err)
	}
	var failure *fault.Error
	if err = edit(b); !errors.As(err, &failure) || failure.Code != "store.changed" {
		t.Fatalf("stale edit %v", err)
	}
	// Unpublished objects are ignored when opening and reading the old catalog.
	if err = os.WriteFile(filepath.Join(dir, ID()+".age"), []byte("torn"), 0600); err != nil {
		t.Fatal(err)
	}
	if len(open().Vaults["default"].Heads(false)) != 10 {
		t.Fatal("staging became live")
	}
}
func TestMembershipConvergesAcrossConcurrentRemoval(t *testing.T) {
	fresh := func() *Store {
		s, err := New()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b, x, d := fresh(), fresh(), fresh(), fresh()
	g := a.Group("default")
	decide := func(actor, subject *Store, remove bool) {
		if err := actor.Decide(g, subject.Member(), remove); err != nil {
			t.Fatal(err)
		}
	}
	decide(a, b, false)
	branch := g.Roster
	branch.Decisions = slices.Clone(branch.Decisions)
	decide(a, x, false)
	decide(x, d, false)
	offline := g.Roster
	g.Roster = branch
	decide(b, a, true)
	if err := g.Roster.Merge(offline); err != nil {
		t.Fatal(err)
	}
	members, err := g.Roster.Active()
	if err != nil || len(members) != 1 {
		t.Fatal("disputed membership applied")
	}
	decide(b, x, false)
	for range 2 {
		active, err := g.Roster.Active()
		if err != nil || !active[d.Fingerprint()].valid() || len(active) != 3 {
			t.Fatal("order-dependent membership")
		}
		slices.Reverse(g.Roster.Decisions)
	}
	// The retiring member was independently removed while rotating offline.
	g.Roster = branch
	decide(a, x, false)
	common := g.Roster
	common.Decisions = slices.Clone(common.Decisions)
	if err := x.decide(g, d.Member(), false, true); err != nil {
		t.Fatal(err)
	}
	decide(d, x, true)
	rotation := g.Roster
	g.Roster = common
	decide(b, x, true)
	if err := g.Roster.Merge(rotation); err != nil {
		t.Fatal(err)
	}
	active, err := g.Roster.Active()
	if err != nil || len(active) != 2 || active[d.Fingerprint()].valid() || active[x.Fingerprint()].valid() {
		t.Fatal("disputed successor retained authority")
	}
	decide(b, d, false)
	prior := lineage{}
	if _, err := g.Roster.evaluate(prior); err != nil || prior.principal(d.Fingerprint()) != d.Fingerprint() {
		t.Fatal("fresh grant inherited disputed history")
	}
	// Mutually unaware removals cannot be combined into an empty live roster.
	g.Roster = branch
	decide(a, b, true)
	other := g.Roster
	g.Roster = branch
	decide(b, a, true)
	if g.Roster.Merge(other) == nil {
		t.Fatal("accepted incompatible removals")
	}
	members, err = g.Roster.Active()
	if err != nil || !members[b.Fingerprint()].valid() {
		t.Fatal("failed merge changed local authority")
	}
}
func TestCycleRejected(t *testing.T) {
	s, _ := New()
	v := s.Vaults["default"]
	a := Fork(nil)
	a.Name = "name"
	a.Fields["value"] = ID()
	if err := v.Append(a, s.Device); err != nil {
		t.Fatal(err)
	}
	b := Fork(a)
	if err := v.Append(b, s.Device); err != nil {
		t.Fatal(err)
	}
	a.Parents = []string{b.ID}
	if v.Index() == nil {
		t.Fatal("cyclic ancestry hid an entry")
	}
}

func TestInterruptedRotation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "vault")
	if err = Create(dir, func(s *Store) error {
		r := Fork(nil)
		r.Name = "fixture"
		id, e := s.Put([]byte("original"))
		if e != nil {
			return e
		}
		r.Fields["value"] = id
		return s.Vaults["default"].Append(r, s.Device)
	}); err != nil {
		t.Fatal(err)
	}
	open := func() *Store {
		s, e := Open(dir)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(s.Close)
		return s
	}
	before := open()
	key := before.Key.String()
	old := before.Vaults["default"].Heads(false)[0].Fields["value"] + ".age"
	data, err := os.ReadFile(filepath.Join(dir, old))
	if err != nil {
		t.Fatal(err)
	}
	if err = before.Rotate(); err != nil {
		t.Fatal(err)
	}
	// Recreate a crash after catalog publication but before retiring the old key.
	if err = os.WriteFile(filepath.Join(dir, old), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "identity"), []byte(key+"\n"+before.Key.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pending := open()
	if !pending.Transition {
		t.Fatal("missing transition")
	}
	if err = pending.Commit(); err != nil {
		t.Fatal(err)
	}
	active := open()
	value, err := active.Value(active.Vaults["default"].Heads(false)[0].Fields["value"])
	if err != nil || string(value) != "original" || active.Transition {
		t.Fatal("failed to finalize")
	}
	if _, err = os.Stat(filepath.Join(dir, old)); !os.IsNotExist(err) {
		t.Fatal("retired ciphertext remains")
	}
}

// Drop the first reply after the receiver publishes. The sender cannot tell
// whether its request committed. A retry must converge without a second grant.
type dropAfterCommit struct {
	io.Writer
	receiver *Store
	prior    [32]byte
}

func (w dropAfterCommit) Write(b []byte) (int, error) {
	if w.receiver.base != w.prior {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(b)
}
func TestLostEnrollmentReply(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err = Create(filepath.Join(root, name), nil); err != nil {
			t.Fatal(err)
		}
	}
	open := func(name string) *Store {
		s, e := Open(filepath.Join(root, name))
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(s.Close)
		return s
	}
	a, b := open("a"), open("b")
	b.Group("default").Accept = a.Fingerprint()
	if err = b.Commit(); err != nil {
		t.Fatal(err)
	}
	route := Route{Host: "fixture", Fingerprint: b.Fingerprint()}
	for _, drop := range []bool{true, false} {
		sender, receiver := open("a"), open("b")
		client, server := net.Pipe()
		_ = client.SetDeadline(time.Now().Add(3 * time.Second))
		var reply io.Writer = server
		if drop {
			reply = dropAfterCommit{server, receiver, receiver.base}
		}
		done := make(chan error, 1)
		go func() { done <- receiver.Serve(server, reply); server.Close() }()
		state, e := sender.ExchangeWith(client, client, "default", "b", route, true, false, false)
		client.Close()
		remoteErr := <-done
		if drop {
			if e == nil || !state.Uncertain || remoteErr == nil {
				t.Fatal("lost reply reported as success")
			}
		} else if e != nil || remoteErr != nil {
			t.Fatalf("retry failed: %v / %v", e, remoteErr)
		}
	}
	for _, name := range []string{"a", "b"} {
		if len(open(name).Group("default").Roster.Decisions) != 1 {
			t.Fatal("duplicate or missing enrollment")
		}
	}
}

// Recreate the c8790fe catalog envelope with fresh keys and a real age value.
// A pending edit, read before enrollment, commits after the membership change.
func TestVersionOneEnrollmentBoundary(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy, err := New()
	if err != nil {
		t.Fatal(err)
	}
	v := legacy.Vaults["default"]
	r := Fork(nil)
	r.Name = "old"
	id, err := legacy.Put([]byte("fixture"))
	if err != nil {
		t.Fatal(err)
	}
	r.Fields["value"] = id
	if err = v.Append(r, legacy.Device); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"Version": 1, "Signing": legacy.Signing, "Groups": map[string]any{}, "Device": legacy.Device, "Vaults": legacy.Vaults})
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := crypt.Encrypt(raw, []age.Recipient{legacy.Key.Recipient()})
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"identity": []byte(legacy.Key.String() + "\n"), catalog: encrypted, id + ".age": legacy.pending[id]} {
		if err = os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	open := func() *Store {
		s, e := Open(dir)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(s.Close)
		return s
	}
	writer, admin := open(), open()
	edits := writer.Vaults["default"]
	change := Fork(edits.Revisions[r.ID])
	change.Description = "after"
	if err = edits.Append(change, writer.Device); err != nil {
		t.Fatal(err)
	}
	peer, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err = admin.Decide(admin.Group("default"), peer.Member(), false); err != nil {
		t.Fatal(err)
	}
	if err = admin.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = writer.CommitEntries(edits, []*Revision{change}); err != nil {
		t.Fatal(err)
	}
	got := open()
	records := got.Vaults["default"].Revisions
	h := historyAccess{principal: peer.Fingerprint()}
	if got.Version != 2 || h.allows(records[r.ID]) || !h.allows(records[change.ID]) {
		t.Fatal("wrong history eligibility across enrollment")
	}
	value, err := got.Value(records[r.ID].Fields["value"])
	if err != nil || string(value) != "fixture" {
		t.Fatal("lost old field")
	}
}
