package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/agensfield/fulla/internal/config"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/store"
)

var commandGroups = map[string]string{
	"peer": "add accept list show rotate remove", "identity": "show rotate finalize", "vault": "list create",
	"transfer": "export verify import", "history": "list show restore",
	"backup": "restore export verify", "remote": "serve",
}

const commands = "docs init add show copy edit list remove move run search info batch resolve migrate vault sync peer identity transfer history backup status doctor completion version remote"
const globalOptions = "--skill --vault --store --config --json --non-interactive --yes --help --version"

func (a *App) completion(p invocation) error {
	if err := p.allow(); err != nil {
		return err
	}
	if p.has("json") {
		return fault.Usage("completion generates shell code and does not support --json")
	}
	if slices.Equal(p.Args, []string{"candidates"}) {
		for _, item := range a.candidates(p.Tail) {
			fmt.Fprintln(a.Out, item)
		}
		return nil
	}
	if len(p.Args) != 1 || len(p.Tail) > 0 {
		return fault.Usage("completion requires bash, zsh, or fish")
	}
	var script string
	switch p.Args[0] {
	case "bash":
		script = `_fulla() {
  local item prefix="${COMP_WORDS[COMP_CWORD]}"
  COMPREPLY=()
  while IFS= read -r item; do
    [[ "$item" == "$prefix"* ]] && COMPREPLY+=("$item")
  done < <(command fulla completion candidates -- "${COMP_WORDS[@]:1:$((COMP_CWORD-1))}" 2>/dev/null)
}
complete -F _fulla fulla
`
	case "zsh":
		script = `#compdef fulla
_fulla() {
  local -a items
  items=("${(@f)$(command fulla completion candidates -- "${words[@]:1:$((CURRENT-2))}" 2>/dev/null)}")
  compadd -- "${items[@]}"
}
compdef _fulla fulla
`
	case "fish":
		script = `function __fulla_candidates
    set -l args (commandline -opc)
    set -e args[1]
    command fulla completion candidates -- $args 2>/dev/null
end
complete -c fulla -f -a '(__fulla_candidates)'
`
	default:
		return fault.Usage("unsupported completion shell; use bash, zsh, or fish")
	}
	_, err := io.WriteString(a.Out, script)
	return err
}

// Shells pass completed words only. Never interpret or complete a child command.
func (a *App) candidates(args []string) []string {
	if slices.Contains(args, "--") {
		return nil
	}
	want := ""
	if len(args) > 0 {
		last := args[len(args)-1]
		if flag, ok := short[last]; ok {
			last = flag
		}
		if strings.HasPrefix(last, "--") && valueFlags[last[2:]] {
			want = last[2:]
			args = args[:len(args)-1]
		}
	}
	p, err := parse(args)
	if err != nil {
		return nil
	}
	var items []string
	if want == "" {
		items = strings.Fields(globalOptions)
		if p.Command == "" {
			return append(strings.Fields(commands), items...)
		}
		if group, ok := commandGroups[p.Command]; ok {
			return append(strings.Fields(group), items...)
		}
		if p.Command == "docs" {
			return []string{"agents"}
		}
		if p.Command == "completion" {
			return []string{"bash", "zsh", "fish"}
		}
		for _, opt := range strings.Fields(options[p.Command]) {
			items = append(items, "--"+opt)
		}
		switch p.Command {
		case "show", "info", "copy", "edit", "remove", "move", "history list", "history show", "history restore", "resolve", "transfer export":
			want = "entry"
		case "sync", "peer show", "peer remove", "peer rotate":
			want = "route"
		}
	}
	if want != "entry" && want != "inject" && want != "input" && want != "vault" && want != "route" {
		return items
	}
	c, err := config.Resolve(config.Flags{Config: p.value("config"), Store: p.value("store")}, a.Getenv)
	if err != nil {
		return items
	}
	s, err := store.Open(c.StorePath)
	if err != nil {
		return items
	}
	defer s.Close()
	if want == "vault" {
		return slices.Sorted(maps.Keys(s.Vaults))
	}
	name := p.value("vault")
	if name == "" {
		name = "default"
	}
	v, err := s.Vault(name)
	if err != nil {
		return items
	}
	if want == "route" {
		return append(items, slices.Sorted(maps.Keys(s.Group(name).Routes))...)
	}
	for _, r := range v.Heads(false) {
		if r.Deleted || want == "inject" && len(r.Env) == 0 {
			continue
		}
		// Use IDs for names that contain shell syntax or are ambiguous.
		ref := r.Name
		if v.Conflict(r) || strings.HasPrefix(ref, "-") || strings.Trim(ref, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._/") != "" {
			ref = v.Short(r.Entry)
		}
		items = append(items, ref)
		if len(r.Fields) > 1 && (want == "input" || p.Command == "show" || p.Command == "edit" || p.Command == "copy") {
			for _, f := range slices.Sorted(maps.Keys(r.Fields)) {
				items = append(items, ref+"::"+f)
			}
		}
	}
	return items
}
