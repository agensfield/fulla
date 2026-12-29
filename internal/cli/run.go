package cli

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/agensfield/fulla/internal/securefs"

	"github.com/agensfield/fulla/internal/config"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/store"
)

type binding struct {
	Kind     string `json:"kind"`
	Target   string `json:"target"`
	Name     string `json:"name"`
	Entry    string `json:"id"`
	Revision string `json:"revision"`
	Field    string `json:"field"`
	object   string
	value    []byte
}

// A nil vault checks explicit destinations before network I/O. Saved
// injections are expanded only against the final snapshot.
func plan(p invocation, v *store.Vault) ([]binding, error) {
	var list []binding
	seen := map[string]bool{}
	chosen := map[string]string{}
	add := func(kind, target string, r *store.Revision, field string) error {
		if kind == "fd" {
			fd, e := strconv.Atoi(target)
			if e != nil || fd < 3 || fd > 255 || strconv.Itoa(fd) != target {
				return fault.Usage("descriptor must be 3 through 255")
			}
		} else if kind != "stdin" && !config.EnvName(target) {
			return fault.Usage("invalid environment name")
		}
		key := target
		if kind == "stdin" {
			key = "0"
		}
		if seen[key] {
			return fault.Usage("duplicate destination: " + target)
		}
		seen[key] = true
		if r == nil {
			return nil
		}
		if rev := chosen[r.Entry]; rev != "" && rev != r.ID {
			return fault.Usage("all fields of an entry must use one revision")
		}
		chosen[r.Entry] = r.ID
		list = append(list, binding{Kind: kind, Target: target, Name: r.Name, Entry: r.Entry, Revision: r.ID, Field: field, object: r.Fields[field]})
		return nil
	}
	for _, ref := range p.Flags["inject"] {
		if v == nil {
			continue
		}
		r, err := v.Use(ref, "")
		if err != nil {
			return nil, err
		}
		if len(r.Env) == 0 {
			return nil, fault.Usage("entry has no --map settings; choose --env ENV=REF")
		}
		for _, target := range slices.Sorted(maps.Keys(r.Env)) {
			if err = add("env", target, r, r.Env[target]); err != nil {
				return nil, err
			}
		}
	}
	for _, kind := range []string{"env", "file", "fd", "input"} {
		for _, arg := range p.Flags[kind] {
			target, ref, ok := strings.Cut(arg, "=")
			if kind == "input" {
				target, ref, kind = "stdin", arg, "stdin"
			} else if !ok || ref == "" {
				return nil, fault.Usage("use DESTINATION=ENTRY[::FIELD]")
			}
			if v == nil {
				if err := add(kind, target, nil, ""); err != nil {
					return nil, err
				}
				continue
			}
			r, field, err := v.Select(ref, "")
			if err != nil {
				return nil, err
			}
			if err = add(kind, target, r, field); err != nil {
				return nil, err
			}
		}
	}
	if len(seen) == 0 && !p.has("inject") {
		return nil, fault.Usage("run requires at least one mapping")
	}
	return list, nil
}
func (a *App) run(p invocation, c *config.Resolved, s *store.Store, v *store.Vault) (data any, resultErr error) {
	if len(p.Args) != 0 || (!p.has("dry-run") && (len(p.Tail) == 0 || p.has("json"))) {
		return nil, fault.Usage("run requires -- COMMAND and owns its streams; use --json only with --dry-run")
	}
	if p.has("inherit") && !p.has("clean-env") {
		return nil, fault.Usage("--inherit requires --clean-env")
	}
	env := map[string]string{}
	if p.has("clean-env") {
		for _, key := range append(c.Run.Inherit, p.Flags["inherit"]...) {
			if !config.EnvName(key) {
				return nil, fault.Usage("invalid inherited name")
			}
			if val, ok := os.LookupEnv(key); ok {
				env[key] = val
			}
		}
	} else {
		for _, kv := range os.Environ() {
			k, val, _ := strings.Cut(kv, "=")
			env[k] = val
		}
	}
	var exe string
	if !p.has("dry-run") {
		var err error
		exe, err = exec.LookPath(p.Tail[0])
		if err != nil {
			return nil, fault.New("run.executable_missing", "cannot resolve executable")
		}
	}
	if p.has("sync") {
		if p.has("dry-run") {
			return nil, fault.Usage("run --dry-run is local; preview changes with sync --dry-run")
		}
		if _, err := plan(p, nil); err != nil {
			return nil, err
		}
		name := p.value("vault")
		if name == "" {
			name = "default"
		}
		// Keep sync diagnostics out of the child's streams. Reopen after publication.
		q := invocation{Command: "sync", Flags: map[string][]string{"yes": p.Flags["yes"], "non-interactive": p.Flags["non-interactive"], "sync": {"true"}, "vault": {name}}}
		if _, err := a.sync(q, s); err != nil {
			return nil, err
		}
		fresh, err := store.Open(s.Dir)
		if err != nil {
			return nil, err
		}
		defer fresh.Close()
		s = fresh
		v, err = s.Vault(name)
		if err != nil {
			return nil, err
		}
	}
	list, err := plan(p, v)
	if err != nil {
		return nil, err
	}
	if p.has("dry-run") {
		a.heading("run · preview")
		for _, b := range list {
			a.line("  %-5s %-16s %s %s::%s  %s", b.Kind, b.Target, a.ink(80, "←"), b.Name, b.Field, a.ink(110, b.Revision[:8]))
		}
		return object{"mappings": list, "dry_run": true}, nil
	}
	var writers sync.WaitGroup
	defer func() {
		writers.Wait()
		for _, b := range list {
			clear(b.value)
		}
	}()
	managed := false
	for i := range list {
		b := &list[i]
		b.value, err = s.Value(b.object)
		if err != nil {
			return nil, err
		}
		if b.Kind == "env" {
			val := string(b.value)
			if strings.IndexByte(val, 0) >= 0 {
				return nil, fault.New("run.invalid_value", "NUL cannot be represented in an environment")
			}
			env[b.Target] = val
		} else {
			managed = true
		}
	}
	environment := func() []string {
		result := []string{}
		for k, val := range env {
			result = append(result, k+"="+val)
		}
		return result
	}
	if !managed {
		if err = syscall.Exec(exe, p.Tail, environment()); err != nil {
			return nil, fault.New("run.exec_failed", "could not replace process with target")
		}
	}
	cmd := &exec.Cmd{Path: exe, Args: p.Tail, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	var dir string
	var private *os.Root
	var readers []*os.File
	for _, b := range list {
		switch b.Kind {
		case "file":
			if dir == "" {
				dir, err = os.MkdirTemp(a.tempBase(), "fulla-run-")
				if err != nil {
					return nil, err
				}
				defer func(path string) {
					if e := os.RemoveAll(path); e != nil {
						problem := fault.New("run.cleanup_failed", "check the private temporary directory after execution")
						problem.Status = 3
						if resultErr == nil {
							resultErr = problem
						} else {
							fmt.Fprintln(a.Err, problem)
						}
					}
				}(dir)
				dir, err = filepath.EvalSymlinks(dir)
				if err != nil {
					return nil, err
				}
				private, err = securefs.Open(dir)
				if err != nil {
					return nil, err
				}
				defer private.Close()
			}
			name := filepath.Join(dir, b.Target)
			if err = securefs.WriteNew(private, b.Target, b.value); err != nil {
				return nil, err
			}
			env[b.Target] = name
		case "fd", "stdin":
			rd, wr, e := os.Pipe()
			if e != nil {
				return nil, e
			}
			readers = append(readers, rd)
			defer rd.Close()
			defer wr.Close()
			if b.Kind == "stdin" {
				cmd.Stdin = rd
			} else {
				fd, _ := strconv.Atoi(b.Target)
				for len(cmd.ExtraFiles) < fd-2 {
					cmd.ExtraFiles = append(cmd.ExtraFiles, nil)
				}
				cmd.ExtraFiles[fd-3] = rd
			}
			writers.Go(func() { defer wr.Close(); _, _ = wr.Write(b.value) })
		}
	}
	cmd.Env = environment()
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(sigs)
	if err = cmd.Start(); err != nil {
		return nil, fault.New("run.exec_failed", "cannot start target")
	}
	for _, rd := range readers {
		rd.Close()
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case sig := <-sigs:
			_ = cmd.Process.Signal(sig)
		case e := <-done:
			if e == nil {
				return nil, nil
			}
			if state := cmd.ProcessState; state != nil {
				if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
					return nil, childExit(128 + ws.Signal())
				}
				return nil, childExit(state.ExitCode())
			}
			return nil, fault.New("run.failed", "target wait failed")
		}
	}
}
