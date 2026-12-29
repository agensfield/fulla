// Package cli owns command dispatch and the public stream contract.
package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/agensfield/fulla/internal/config"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/store"
	"golang.org/x/term"
)

//go:embed agents.md
var agentGuide string

var Version = "0.1.0-dev"

type App struct {
	In       io.Reader
	Out, Err io.Writer
	Getenv   func(string) string
	human    strings.Builder
	color    bool
	width    int
}
type childExit int

func (e childExit) Error() string { return "child exited" }

type commandResult struct {
	data     any
	warnings []any
}
type object = map[string]any

func (a *App) Main(args []string) (status int) {
	if a.In == nil {
		a.In = os.Stdin
	}
	if a.Out == nil {
		a.Out = os.Stdout
	}
	if a.Err == nil {
		a.Err = os.Stderr
	}
	if a.Getenv == nil {
		a.Getenv = os.Getenv
	}
	a.human.Reset()
	a.width = 88
	if f, ok := a.Out.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		a.color = a.Getenv("NO_COLOR") == "" && a.Getenv("TERM") != "dumb"
		if w, _, err := term.GetSize(int(f.Fd())); err == nil {
			a.width = w
		}
	}
	p, err := parse(args)
	machine := p.has("json")
	if machine {
		a.color = false
	}
	if err != nil {
		for _, arg := range args {
			if arg == "--" {
				break
			}
			if arg == "--json" || arg == "-j" {
				machine = true
			}
		}
	}
	result := object{"schema": "fulla.cli/v1", "command": p.Command}
	fail := func(err error) int {
		var exit childExit
		if errors.As(err, &exit) {
			return int(exit)
		}
		var problem *fault.Error
		if !errors.As(err, &problem) {
			problem = fault.New("operation.failed", "operation failed; check store and input paths")
			if errors.Is(err, os.ErrPermission) {
				problem = fault.New("store.permission_denied", "permission denied; check ownership and access")
			}
		}
		if machine {
			result["ok"] = false
			result["error"] = problem
			_ = json.NewEncoder(a.Out).Encode(result)
		} else {
			fmt.Fprintln(a.Err, problem)
		}
		return problem.Status
	}
	defer func() {
		if r := recover(); r != nil {
			if debugPanics {
				panic(r)
			}
			status = fail(fault.New("internal.failure", "unexpected internal failure"))
		}
	}()
	if err != nil {
		return fail(err)
	}
	data, err := a.dispatch(p)
	if err != nil {
		return fail(err)
	}
	if data == nil {
		return 0
	}
	warnings := []any{}
	if res, ok := data.(commandResult); ok {
		data = res.data
		warnings = res.warnings
	}
	if machine {
		result["ok"] = true
		result["data"] = data
		result["warnings"] = warnings
		err = json.NewEncoder(a.Out).Encode(result)
	} else {
		for _, warning := range warnings {
			fmt.Fprintln(a.Err, warning)
		}
		_, err = io.WriteString(a.Out, a.human.String())
	}
	if err != nil {
		return 3
	}
	return 0
}

const writeOptions = "stdin from-fd from-file generate length alphabet field-file field-fd map description service tag dry-run"

const recoveryFlags = "identity passphrase passphrase-fd"

var options = map[string]string{
	"identity finalize": "", "identity rotate": "", "peer rotate": "expect-fingerprint",
	"sync": "dry-run history", "remote serve": "", "peer add": "host remote-store remote-binary ssh-config expect-fingerprint", "peer accept": "expect-fingerprint", "peer list": "", "peer show": "", "peer remove": "",
	"migrate":       "source dry-run",
	"backup export": "recipient passphrase passphrase-fd output", "backup verify": recoveryFlags, "backup restore": recoveryFlags,
	"transfer export": "all recipient passphrase passphrase-fd output manifest", "transfer verify": recoveryFlags, "transfer import": recoveryFlags,
	"init": "no-history dry-run", "add": writeOptions, "edit": writeOptions, "move": "dry-run", "remove": "dry-run", "batch": "dry-run",
	"show": "revision", "copy": "revision clear-after no-clear", "history list": "", "history show": "revision", "history restore": "revision dry-run", "resolve": "revision heads as dry-run",
	"search": "all-vaults tag service limit", "list": "all-vaults tag service", "info": "revision",
	"run":    "env inject fd input file dry-run clean-env inherit sync",
	"status": "", "doctor": "deep", "identity show": "", "vault list": "", "vault create": "no-history",
}

func (a *App) dispatch(p invocation) (any, error) {
	if p.has("version") || p.Command == "version" {
		a.line("%s", Version)
		return object{"version": Version}, nil
	}
	if p.has("skill") || p.Command == "docs" && !p.has("help") {
		if p.has("skill") && p.Command != "" || p.Command == "docs" && !slices.Equal(p.Args, []string{"agents"}) || len(p.Tail) > 0 {
			return nil, fault.Usage("use fulla docs agents or fulla --skill")
		}
		if err := p.allow("skill"); err != nil {
			return nil, err
		}
		a.human.WriteString(agentGuide)
		return object{"topic": "agents", "version": Version, "text": agentGuide}, nil
	}
	if p.has("help") || p.Command == "" {
		a.help(p)
		return object{"help": a.human.String()}, nil
	}
	if len(p.Tail) > 0 && p.Command != "run" && p.Command != "completion" {
		return nil, fault.Usage("unexpected arguments after --")
	}
	if p.Command == "completion" {
		return nil, a.completion(p)
	}
	flags, ok := options[p.Command]
	if !ok {
		return nil, fault.Usage("unknown command; see fulla --help")
	}
	if err := p.allow(strings.Fields(flags)...); err != nil {
		return nil, err
	}
	c, err := config.Resolve(config.Flags{Config: p.value("config"), Store: p.value("store")}, a.Getenv)
	if err != nil {
		return nil, err
	}
	if p.Command == "migrate" {
		return a.migrate(p, c.StorePath)
	}
	if strings.HasPrefix(p.Command, "transfer ") || strings.HasPrefix(p.Command, "backup ") {
		return a.archive(p, c.StorePath)
	}
	vault := p.value("vault")
	if vault == "" {
		vault = "default"
	}
	if p.Command == "init" {
		if len(p.Args) != 0 || vault != "default" {
			return nil, fault.Usage("init creates the default vault; use vault create for another")
		}
		if !p.has("dry-run") {
			if err = a.confirm(p, fmt.Sprintf("Create a private store at %q? [y/N] ", c.StorePath)); err != nil {
				return nil, err
			}
			err = store.Create(c.StorePath, func(s *store.Store) error { s.Vaults["default"].NoHistory = p.has("no-history"); return nil })
			if err != nil {
				return nil, err
			}
		}
		a.line("%s %q", verb(p, "Create", "Created"), c.StorePath)
		return object{"store": c.StorePath, "dry_run": p.has("dry-run"), "vault": vault}, nil
	}
	s, err := store.Open(c.StorePath)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	v, err := s.Vault(vault)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(p.Command, "peer ") {
		return a.peer(p, s, vault)
	}
	switch p.Command {
	case "identity finalize":
		if len(p.Args) > 0 || p.has("vault") || !s.Transition {
			return nil, fault.Usage("requires a pending identity transition")
		}
		if err = a.confirm(p, "Keep only the identity that opened this catalog? [y/N] "); err != nil {
			return nil, err
		}
		a.line("Identity finalized.")
		return object{"fingerprint": s.Fingerprint()}, s.Commit()
	case "identity rotate":
		if len(p.Args) > 0 || p.has("vault") {
			return nil, fault.Usage("identity rotate affects the entire store")
		}
		if err := a.confirm(p, "Re-encrypt all history and require approval of the new fingerprint? [y/N] "); err != nil {
			return nil, err
		}
		old := s.Fingerprint()
		if err = s.Rotate(); err != nil {
			return nil, err
		}
		a.line("Identity rotated. Approve the new fingerprint on peers. Credentials themselves are unchanged.\n%s", s.Fingerprint())
		return object{"previous": old, "fingerprint": s.Fingerprint(), "recipient": s.Key.Recipient().String()}, nil
	case "remote serve":
		if len(p.Args) > 0 || p.has("json") {
			return nil, fault.Usage("remote serve owns its streams")
		}
		return nil, s.Serve(a.In, a.Out)
	case "sync":
		return a.sync(p, s)
	case "vault create":
		if len(p.Args) != 1 {
			return nil, fault.Usage("vault create NAME")
		}
		if err = s.CreateVault(p.Args[0], p.has("no-history")); err != nil {
			return nil, err
		}
		a.line("Created vault %s", p.Args[0])
		return object{"vault": p.Args[0]}, s.Commit()
	case "vault list", "identity show", "status", "doctor":
		if len(p.Args) != 0 {
			return nil, fault.Usage("unexpected positional arguments")
		}
		if p.Command == "vault list" {
			names := slices.Sorted(maps.Keys(s.Vaults))
			for _, n := range names {
				a.line("%s", n)
			}
			return object{"vaults": names}, nil
		}
		if p.Command == "identity show" {
			a.line("%s\n%s", s.Key.Recipient(), s.Fingerprint())
			return object{"device": s.Device, "recipient": s.Key.Recipient().String(), "fingerprint": s.Fingerprint()}, nil
		}
		if p.Command == "doctor" {
			if err := s.CheckFiles(); err != nil {
				return nil, err
			}
		}
		count := len(v.Heads(false))
		conflicts := 0
		for _, r := range v.Heads(false) {
			if v.Conflict(r) {
				conflicts++
			}
		}
		if p.has("deep") {
			for _, r := range v.Revisions {
				for _, id := range r.Fields {
					b, err := s.Value(id)
					if err != nil {
						return nil, err
					}
					clear(b)
				}
			}
		}
		a.heading(vault + "  /  " + p.Command)
		a.line("  %s entries   %s revisions", a.ink(80, fmt.Sprint(count)), a.ink(110, fmt.Sprint(len(v.Revisions))))
		if conflicts > 0 {
			a.line("  %s  review history before use", a.ink(209, fmt.Sprintf("%d conflicting heads", conflicts)))
		}
		if p.Command == "doctor" {
			a.line("  %s  %s", a.ink(80, "✓"), map[bool]string{true: "layout and selected vault values verified", false: "layout checked · use --deep to read values"}[p.has("deep")])
		}
		a.line("%q", s.Dir)
		pending := s.Pending(vault)
		waiting := s.Waiting(vault)
		for _, fp := range waiting {
			a.line("  %s  %s", a.ink(222, "no direct confirmation · relay possible"), fp)
		}
		if len(pending) > 0 {
			a.line("Pending outbound: %s", strings.Join(pending, ", "))
		}
		if s.Transition {
			a.line("Interrupted identity cleanup; run identity finalize")
		}

		return object{"vault": vault, "entries": count, "revisions": len(v.Revisions), "conflicts": conflicts, "deep": p.has("deep"), "identity_cleanup_pending": s.Transition, "store_path": s.Dir, "pending": pending, "unconfirmed_inbound": waiting, "sources": c.Sources}, nil
	case "list", "info", "search", "history list", "history show":
		return a.inspect(p, s, v, vault)
	case "show":
		return a.show(p, s, v)
	case "copy":
		result, e := a.copy(p, c, s, v)
		if e == nil {
			a.line("Copied.")
		}
		return result, e
	case "run":
		return a.run(p, c, s, v)
	default:
		result, err := a.mutate(p, c, s, v)
		if err != nil || p.has("dry-run") {
			return result, err
		}
		if row, ok := result.(object); ok {
			row["unconfirmed_inbound"] = s.Waiting(vault)
		}
		if !c.SyncAfterWrite || len(s.Pending(vault)) == 0 {
			return result, err
		}
		// Publication succeeded independently. A failed push is a warning, so
		// unattended callers never repeat a committed add as if it had failed.
		q := invocation{Command: "sync", Flags: map[string][]string{"yes": {"true"}, "vault": {vault}}}
		if p.has("json") {
			q.Flags["json"] = []string{"true"}
		}
		if _, err = a.syncWithin(q, s, 2*time.Second); err != nil {
			return commandResult{data: result, warnings: []any{"saved locally; propagation pending, run fulla sync --yes"}}, nil
		}
		return result, nil
	}
}
