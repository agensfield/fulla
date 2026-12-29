package cli

import (
	"strings"

	"github.com/agensfield/fulla/internal/fault"
)

var aliases = map[string]string{"setup": "init", "new": "add", "create": "add", "get": "show", "cat": "show", "clip": "copy", "update": "edit", "ls": "list", "rm": "remove", "delete": "remove", "del": "remove", "mv": "move", "rename": "move", "exec": "run", "st": "status", "check": "doctor", "diagnose": "doctor"}

type invocation struct {
	Command string
	Args    []string
	Flags   map[string][]string
	Tail    []string
}

func words(names string) map[string]bool {
	m := map[string]bool{}
	for _, name := range strings.Fields(names) {
		m[name] = true
	}
	return m
}

var booleanFlags = words("skill sync passphrase json non-interactive yes help version stdin generate dry-run no-history deep clean-env no-clear all-vaults all history")
var valueFlags = words("limit as store config vault from-fd from-file length alphabet env inherit clear-after recipient identity output manifest passphrase-fd expect-fingerprint host remote-store remote-binary ssh-config heads revision tag service description map field-file field-fd inject fd file input source")
var repeat = words("env inherit recipient tag map field-file field-fd inject fd file source from-file from-fd")
var short = map[string]string{"-h": "--help", "-v": "--version", "-i": "--inject", "-y": "--yes", "-n": "--dry-run", "-j": "--json"}

func parse(args []string) (invocation, error) {
	p := invocation{Args: []string{}, Flags: map[string][]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.Tail = args[i+1:]
			break
		}
		if opt, ok := short[a]; ok {
			a = opt
		}
		if strings.HasPrefix(a, "-") {
			if !strings.HasPrefix(a, "--") {
				return p, fault.Usage("unknown short option")
			}
			name, value, has := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			if booleanFlags[name] {
				if has {
					return p, fault.Usage("boolean option does not accept a value")
				}
				p.Flags[name] = append(p.Flags[name], "true")
				continue
			}
			if !valueFlags[name] {
				return p, fault.Usage("unknown option: --" + name)
			}
			if !has {
				i++
				if i >= len(args) {
					return p, fault.Usage("missing value for --" + name)
				}
				value = args[i]
			}
			if value == "" {
				return p, fault.Usage("empty value for --" + name)
			}
			p.Flags[name] = append(p.Flags[name], value)
			continue
		}
		if p.Command == "" {
			p.Command = a
			if canonical, ok := aliases[a]; ok {
				p.Command = canonical
			}
		} else {
			p.Args = append(p.Args, a)
		}
	}
	if p.Command == "sync" && len(p.Args) == 1 && p.Args[0] == "status" && !p.has("yes") && !p.has("dry-run") && !p.has("history") {
		p.Command = "status"
		p.Args = nil
	}
	if _, ok := commandGroups[p.Command]; ok && len(p.Args) > 0 {
		sub := p.Args[0]
		if sub == "ls" {
			sub = "list"
		}
		if sub == "rm" {
			sub = "remove"
		}
		p.Command += " " + sub
		p.Args = p.Args[1:]
	}
	for name, values := range p.Flags {
		if len(values) > 1 && !repeat[name] {
			return p, fault.Usage("duplicate option: --" + name)
		}
	}
	return p, nil
}
func (p invocation) has(name string) bool { return len(p.Flags[name]) > 0 }
func (p invocation) value(name string) string {
	v := p.Flags[name]
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func (p invocation) allow(names ...string) error {
	allowed := map[string]bool{"json": true, "non-interactive": true, "yes": true, "help": true, "version": true, "store": true, "config": true, "vault": true}
	for _, name := range names {
		allowed[name] = true
	}
	for name := range p.Flags {
		if !allowed[name] {
			return fault.Usage("option --" + name + " is not valid for " + p.Command)
		}
	}
	return nil
}
