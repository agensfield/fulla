package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/store"
)

func (a *App) peer(p invocation, s *store.Store, vault string) (any, error) {
	g := s.Group(vault)
	members, err := g.Roster.Active()
	if err != nil {
		return nil, err
	}
	fp := p.value("expect-fingerprint")
	if p.Command == "peer rotate" || p.Command == "peer add" || p.Command == "peer accept" {
		b, e := hex.DecodeString(strings.TrimPrefix(fp, "SHA256:"))
		if e != nil || len(b) != 32 || !strings.HasPrefix(fp, "SHA256:") || fp == s.Fingerprint() {
			return nil, fault.Interaction("check fulla identity show independently on the other machine and supply --expect-fingerprint SHA256:…")
		}
	}
	switch p.Command {
	case "peer accept":
		if len(p.Args) > 0 || (len(g.Roster.Decisions) == 0 && len(s.Vaults[vault].Revisions) != 0) {
			return nil, fault.Usage("initial enrollment requires an empty vault")
		}
		g.Accept = fp
		a.line("Ready for enrollment by %s", fp)
		return object{"accept": fp}, s.Commit()
	case "peer list":
		if len(p.Args) != 0 {
			return nil, fault.Usage("peer list takes no arguments")
		}
		a.heading(vault + " · members")
		ids := slices.Sorted(maps.Keys(members))
		for _, id := range ids {
			label := "inbound"
			if id == s.Fingerprint() {
				label = "this machine"
			}
			for alias, r := range g.Routes {
				if r.Fingerprint == id {
					label = alias
				}
			}
			a.line("%-14s %s", label, id)
		}
		return object{"members": ids, "routes": g.Routes, "accept": g.Accept}, nil
	}
	if len(p.Args) != 1 {
		return nil, fault.Usage("provide one peer alias")
	}
	alias := p.Args[0]
	if p.Command == "peer add" {
		if old, ok := g.Routes[alias]; ok && old.Fingerprint != fp {
			return nil, fault.Usage("use peer rotate to repin an existing route")
		}
		route := store.Route{Host: p.value("host"), Binary: p.value("remote-binary"), Store: p.value("remote-store"), Config: p.value("ssh-config"), Fingerprint: fp}
		if route.Host == "" {
			route.Host = alias
		}
		if strings.Trim(alias, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") != "" || alias == "" {
			return nil, fault.Usage("invalid alias")
		}
		result, e := contact(context.Background(), s, vault, alias, route, true, false, false)
		if e != nil {
			return nil, e
		}
		a.line("Enrolled %s · sync to exchange entries", alias)
		return result, nil
	}
	id, err := g.Address(alias)
	if err != nil {
		return nil, err
	}
	m, ok := members[id]
	if p.Command == "peer rotate" {
		route, ok := g.Routes[alias]
		if !ok || route.Fingerprint == fp {
			return nil, fault.Usage("select a route and independently verified new fingerprint")
		}

		route.Fingerprint = fp
		result, e := contact(context.Background(), s, vault, alias, route, true, false, false)
		if e != nil {
			return nil, e
		}
		a.line("Rotated %s", alias)
		return result, nil
	}
	if !ok && p.Command != "peer remove" {
		return nil, fault.New("peer.not_found", "unknown or removed peer")
	}
	if p.Command == "peer show" {
		a.line("%s  %s", alias, id)
		return object{"fingerprint": id, "member": m, "route": g.Routes[alias]}, nil
	}
	if err = a.confirm(p, fmt.Sprintf("Remove %s from %s? Existing copies remain. [y/N] ", id, vault)); err != nil {
		return nil, err
	}
	if ok {
		if err = s.Decide(g, m, true); err != nil {
			return nil, err
		}
	} else if _, exists := g.Routes[alias]; !exists {
		return nil, fault.New("peer.not_found", "unknown peer")
	}
	maps.DeleteFunc(g.Routes, func(_ string, r store.Route) bool { return r.Fingerprint == id })
	a.line("Removed %s. Sync other members to propagate.", id)
	return object{"removed": id}, s.Commit()
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func contact(parent context.Context, s *store.Store, vault, alias string, r store.Route, enroll, dry, history bool) (store.Exchange, error) {
	var result store.Exchange
	if r.Host == "" || strings.HasPrefix(r.Host, "-") || strings.ContainsFunc(r.Host, func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }) {
		return result, fault.Usage("invalid SSH host")
	}
	for _, path := range []string{r.Binary, r.Store, r.Config} {
		if path != "" && (!filepath.IsAbs(path) || strings.ContainsFunc(path, unicode.IsControl)) {
			return result, fault.Usage("use absolute paths for remote binary, store or SSH config")
		}
	}
	cmd := "exec fulla"
	if r.Binary != "" {
		cmd = "exec " + quote(r.Binary)
	}
	if r.Store != "" {
		cmd += " --store " + quote(r.Store)
	}
	cmd += " --non-interactive remote serve"
	args := []string{"-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes", "-oConnectTimeout=8"}
	if r.Config != "" {
		args = append(args, "-F", r.Config)
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	ssh := exec.CommandContext(ctx, "ssh", append(args, "--", r.Host, cmd)...)
	ssh.WaitDelay = 2 * time.Second
	stdin, err := ssh.StdinPipe()
	if err != nil {
		return result, err
	}
	stdout, err := ssh.StdoutPipe()
	if err != nil {
		return result, err
	}
	if err = ssh.Start(); err != nil {
		return result, fault.New("peer.transport", "failed to start OpenSSH")
	}
	result, err = s.ExchangeWith(stdout, stdin, vault, alias, r, enroll, dry, history)
	stdin.Close()

	wait := ssh.Wait()
	var exit *exec.ExitError
	if errors.As(wait, &exit) && exit.ExitCode() == 255 && !result.Uncertain && !result.Remote && !result.Local {
		return result, fault.New("peer.transport", "OpenSSH failed; check host key, connectivity and batch login")
	}
	if err == nil && wait != nil {
		problem := fault.New("peer.transport", "SSH session did not close cleanly")
		if result.Remote || result.Local {
			problem.Status = 3
			problem.Details["state"] = result
		}
		return result, problem
	}
	return result, err
}

func (a *App) sync(p invocation, s *store.Store) (any, error) {
	return a.syncWithin(p, s, 0)
}
func (a *App) syncWithin(p invocation, s *store.Store, budget time.Duration) (any, error) {
	ctx := context.Background()
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	if p.has("history") && len(p.Args) != 1 {
		return nil, fault.Usage("--history requires one named peer")
	}
	if len(p.Args) > 1 {
		return nil, fault.Usage("sync [PEER]")
	}
	dry := p.has("dry-run")
	if !dry {
		if err := a.confirm(p, "Sync changes including deletions? [y/N] "); err != nil {
			return nil, err
		}
	}
	results := []object{}
	waiting := map[string][]string{}
	shared := false
	failed := false
	applied := false
	for _, vault := range slices.Sorted(maps.Keys(s.Vaults)) {
		if p.has("history") && !p.has("vault") && vault != "default" {
			continue
		}
		if p.has("vault") && p.value("vault") != vault {
			continue
		}
		g := s.Group(vault)
		active, err := g.Roster.Active()
		if err != nil {
			return nil, err
		}
		shared = shared || len(active) > 1
		if len(p.Args) == 0 {
			if w := s.Waiting(vault); len(w) > 0 {
				waiting[vault] = w
			}
		}
		for _, alias := range slices.Sorted(maps.Keys(g.Routes)) {
			if len(p.Args) == 1 && alias != p.Args[0] {
				continue
			}
			route := g.Routes[alias]
			if _, ok := active[route.Fingerprint]; !ok {
				continue
			}
			// Each peer gets a fresh committed snapshot, never a failed peer's staging.
			var result store.Exchange
			var e error
			for attempt := 0; attempt < 2; attempt++ {
				current, err := store.Open(s.Dir)
				if err != nil {
					return nil, err
				}
				currentRoute, exists := current.Group(vault).Routes[alias]
				if !exists || currentRoute.Fingerprint != route.Fingerprint {
					current.Close()
					e = fault.New("peer.changed", "route changed during sync")
					break
				}
				result, e = contact(ctx, current, vault, alias, currentRoute, false, dry, p.has("history"))
				current.Close()
				var why *fault.Error
				if !errors.As(e, &why) || (why.Code != "sync.busy" && why.Code != "store.changed") {
					break
				}
			}
			row := object{"vault": vault, "peer": alias, "state": result}
			results = append(results, row)
			applied = applied || result.Remote || result.Local || result.Uncertain
			if e != nil {
				failed = true
				var problem *fault.Error
				if !errors.As(e, &problem) {
					problem = fault.New("peer.transport", "check the SSH route and host key")
				}
				row["error"] = problem
				if !p.has("json") {
					fmt.Fprintf(a.Err, "%s / %s: %s\n", vault, alias, problem)
				}
				continue
			}
			label := vault + " / " + alias
			if dry {
				label += "  ·  preview"
			}
			a.heading(label)
			for _, m := range result.Membership {
				arrow := "→"
				if m.Direction == "pull" {
					arrow = "←"
				}
				a.line("%s %s %s", a.ink(222, arrow), a.ink(222, m.Action), m.Fingerprint)
			}
			for _, ch := range result.Push {
				a.line("%s %-8s %s", a.ink(80, "→"), ch.Action, ch.Name)
			}
			for _, ch := range result.Pull {
				a.line("%s %-8s %s", a.ink(110, "←"), ch.Action, ch.Name)
			}
			if len(result.Push)+len(result.Pull)+len(result.Membership)+len(result.Conflicts) == 0 {
				a.line("Current entries up to date.")
			}
			if result.Withheld > 0 {
				a.line("  %d older revisions outside automatic sharing", result.Withheld)
			}
			for _, name := range result.Conflicts {
				a.line("%s %s", a.ink(209, "conflict"), name)
			}
		}
	}
	if len(results) == 0 && len(p.Args) > 0 {
		return nil, fault.New("peer.not_found", "no active route for this peer")
	}
	if failed {
		err := fault.New("sync.failed", "some peers did not sync; review their status and retry")
		if applied {
			err.Code = "sync.partial"
			err.Status = 3
		}
		err.Details["peers"] = results
		return nil, err
	}
	if len(results) == 0 && (shared || p.has("sync")) {
		e := fault.New("sync.no_route", "no active outgoing route; a peer must connect or you must configure a route")
		e.Details["unconfirmed_inbound"] = waiting
		return nil, e
	}
	for _, name := range slices.Sorted(maps.Keys(waiting)) {
		a.line("%s · %d peer(s) without direct confirmation · relay possible", name, len(waiting[name]))
	}
	if len(results) == 0 {
		a.line("Local vault · no outgoing routes.")
	}
	return object{"peers": results, "dry_run": dry, "unconfirmed_inbound": waiting}, nil
}
