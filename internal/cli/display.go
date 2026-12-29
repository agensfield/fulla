package cli

import (
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/store"
)

func (a *App) line(format string, args ...any) { fmt.Fprintf(&a.human, format+"\n", args...) }
func (a *App) ink(n int, s string) string {
	if !a.color {
		return s
	}
	return fmt.Sprintf("\x1b[38;5;%dm%s\x1b[0m", n, s)
}
func (a *App) heading(name string) { a.line("%s  %s", a.ink(222, "ᚠ fulla"), a.ink(110, name)) }
func verb(p invocation, preview, done string) string {
	if p.has("dry-run") {
		return preview
	}
	return done
}
func (a *App) help(p invocation) {
	a.heading("local secrets · shared by choice")
	if p.Command != "" {
		if group, ok := commandGroups[p.Command]; ok {
			a.line("fulla %s  %s", p.Command, group)
			return
		}
		a.line("fulla %s  %s", p.Command, usage[p.Command])
		if flags := options[p.Command]; flags != "" {
			line := ""
			for _, opt := range strings.Fields(flags) {
				if len(line)+len(opt)+4 > a.width && line != "" {
					a.line("%s", line)
					line = ""
				}
				line += "  --" + opt
			}
			a.line("%s", line)
		}
		switch p.Command {
		case "batch":
			a.line("\n  Supply a JSON array of argument arrays, one operation per row.")
			a.line(`  [["add","ci/key","--from-file","./key"],`)
			a.line(`   ["move","ci/key","ci/deploy"]]`)
			a.line("  Use add, edit, move or remove. Put --vault and --yes on batch.")
		case "run":
			a.line("\n  -i ENTRY expands its --map settings. Repeat mappings as needed.")
			a.line("  Pin a version with @ENTRY~REVISION::FIELD.")
			a.line("  fulla run -i ci --file KEY_FILE=deploy::key -n")
			a.line("  fulla run --env TOKEN=ci::token -- ./deploy")
		case "add", "edit":
			a.line("\n  Provide one file or descriptor per entry, or name fields on one entry.")
			a.line("  fulla add ci --field-file user=./user --field-fd token=3 --map TOKEN=token")
		case "move":
			a.line("  Rename one field with fulla move ci::old ci::new. Mappings follow it.")
		case "remove":
			a.line("  Use ci::field to remove a field. Name the entry to remove it entirely.")
		case "sync":
			a.line("\n  -n previews both directions. -y applies changes including deletions.")
			a.line("  --history also sends retained values to one named peer.")
		case "resolve":
			a.line("\n  Copy heads and the chosen revision from history list NAME --json.")
		}
	} else {
		a.line("\n  %s     init  add  edit  show  copy  list  search  info", a.ink(80, "daily"))
		a.line("  %s    move  remove  batch  history  resolve  run", a.ink(80, "change"))
		a.line("  %s    vault  identity  peer  sync  status  doctor", a.ink(80, "fleet"))
		a.line("  %s    migrate  backup  transfer  completion  version", a.ink(80, "tools"))
		a.line("\n  fulla add ci/token --stdin\n  fulla search deploy\n  fulla run -i ci/publish --dry-run\n  fulla run --env TOKEN=ci/token -- ./deploy")
	}
	a.line("\n  --vault NAME  --store DIR  --config PATH  --json  --non-interactive  --yes")
}

var usage = map[string]string{
	"init": "[--no-history] [--yes]", "copy": "REF [--clear-after DURATION]", "list": "[TEXT...] [--all-vaults]",
	"vault create": "NAME [--no-history]", "completion": "bash | zsh | fish",
	"identity rotate": "--yes", "history show": "NAME --revision ID",
	"sync":     "[PEER] [--dry-run | --yes] [--history]",
	"peer add": "ALIAS [--host SSH_HOST] --expect-fingerprint SHA256:…", "peer show": "ALIAS",
	"peer rotate": "ALIAS --expect-fingerprint SHA256:…", "peer accept": "--expect-fingerprint SHA256:…",
	"peer remove":     "ALIAS | FINGERPRINT --yes",
	"migrate":         "--source LABEL=PA_DIR [--source LABEL=PA_DIR ...] [--dry-run | --yes]",
	"backup export":   "--output FILE (--recipient RECIPIENT | --passphrase)",
	"backup restore":  "ARCHIVE (--identity FILE | --passphrase) --store NEW_DIR --yes",
	"backup verify":   "ARCHIVE (--identity FILE | --passphrase)",
	"transfer export": "NAME... --output FILE (--recipient RECIPIENT | --passphrase)",
	"transfer import": "ARCHIVE [--identity FILE | --passphrase] --yes",
	"transfer verify": "ARCHIVE (--identity FILE | --passphrase)",

	"add":  "NAME... [--stdin | --generate | --from-file PATH | --field-file KEY=PATH] [--map ENV=KEY]",
	"edit": "NAME[::FIELD]... [--stdin | --from-file PATH | --field-file KEY=PATH]",
	"show": "NAME[::FIELD] | REF... --json", "run": "[-i ENTRY] [--env ENV=REF] [--file ENV=REF] [--fd N=REF] [--input REF] -- COMMAND ...",
	"batch": "MANIFEST.json [--dry-run]", "move": "OLD NEW [OLD NEW ...]", "search": "TEXT [--tag TAG]", "remove": "NAME...", "info": "NAME | @ID",
	"history restore": "NAME --revision ID", "resolve": "NAME --revision ID --heads ID,ID [--as NEW_NAME]", "history list": "NAME",
}

func relative(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
func metadata(v *store.Vault, r *store.Revision) object {
	return object{"heads": v.Expected(r.Entry), "id": r.Entry, "short_id": v.Short(r.Entry), "name": r.Name, "revision": r.ID, "current": v.IsHead(r), "available": len(r.Fields) > 0, "parents": r.Parents, "device": r.Device, "updated": r.Time, "description": r.Description, "service": r.Service, "tags": r.Tags, "fields": slices.Sorted(maps.Keys(r.Fields)), "env": r.Env, "deleted": r.Deleted, "conflict": v.Conflict(r)}
}
func (a *App) inspect(p invocation, s *store.Store, v *store.Vault, vault string) (any, error) {
	if p.Command == "info" || strings.HasPrefix(p.Command, "history") {
		if len(p.Args) != 1 {
			return nil, fault.Usage("specify one entry")
		}
		if p.Command == "history list" {
			rs, err := v.Versions(p.Args[0])
			if err != nil {
				return nil, err
			}
			rows := []object{}
			if v.Conflict(rs[0]) {
				a.line("Heads  %s", v.Expected(rs[0].Entry))
			}
			for _, r := range rs {
				rows = append(rows, metadata(v, r))
				suffix := ""
				if !v.IsHead(r) && !r.Deleted && len(r.Fields) == 0 {
					suffix = " unavailable"
				}
				if v.IsHead(r) {
					suffix = " current"
				}
				if r.Deleted {
					suffix += " removed"
				}
				when := " "
				if !r.Time.IsZero() {
					when = relative(r.Time)
				}
				a.line("%s  %s  %s%s", a.ink(80, r.ID[:10]), when, r.Name, suffix)
			}
			return object{"revisions": rows}, nil
		}
		r, err := v.Lookup(p.Args[0], p.value("revision"), true)
		if err != nil {
			return nil, err
		}
		a.heading(vault)
		a.line("%s  %s  %s", r.Name, a.ink(80, v.Short(r.Entry)), relative(r.Time))
		if r.Description != "" {
			a.line("%s", r.Description)
		}
		if r.Service != "" || len(r.Tags) > 0 {
			a.line("%s  %s", r.Service, strings.Join(r.Tags, " · "))
		}
		if r.Deleted {
			a.line("Removed")
		}
		for _, f := range slices.Sorted(maps.Keys(r.Fields)) {
			dst := []string{}
			for k, src := range r.Env {
				if f == src {
					dst = append(dst, k)
				}
			}
			slices.Sort(dst)
			if len(dst) > 0 {
				a.line("  %-16s %s", f, a.ink(80, "→ "+strings.Join(dst, ", ")))
			} else {
				a.line("  %s", f)
			}
		}
		a.line("Revision  %s", r.ID)
		row := metadata(v, r)
		row["vault"] = vault
		return row, nil
	}
	names := []string{vault}
	if p.has("all-vaults") {
		names = slices.Sorted(maps.Keys(s.Vaults))
	}
	rows := []object{}
	for _, name := range names {
		v = s.Vaults[name]
		for _, r := range v.Heads(false) {
			if p.has("service") && !strings.EqualFold(r.Service, p.value("service")) {
				continue
			}
			fields := slices.Sorted(maps.Keys(r.Fields))
			text := strings.ToLower(strings.Join([]string{r.Name, r.Description, r.Service, strings.Join(r.Tags, " "), strings.Join(fields, " ")}, " "))
			match := true
			for _, t := range p.Flags["tag"] {
				match = match && slices.Contains(r.Tags, t)
			}
			for _, term := range p.Args {
				match = match && strings.Contains(text, strings.ToLower(term))
			}
			if !match {
				continue
			}
			row := metadata(v, r)
			row["vault"] = name
			rows = append(rows, row)
			title := r.Name
			if p.has("all-vaults") {
				title = name + " / " + title
			}
			if v.Conflict(r) {
				title += "  " + a.ink(209, "conflict "+r.ID[:8])
			}
			if p.Command == "list" {
				a.line("%s", title)
				continue
			}
			if len(rows) == 1 {
				a.heading("search")
			}
			if a.width < 64 || utf8.RuneCountInString(title) > 26 {
				a.line("%s  %s", a.ink(80, v.Short(r.Entry)), title)
				if r.Description != "" {
					a.line("  %s", r.Description)
				}
			} else {
				a.line("%s  %-26s  %s", a.ink(80, v.Short(r.Entry)), title, r.Description)
			}
		}
	}
	if len(rows) == 0 && p.Command == "search" {
		a.line("No matches.")
	}
	return object{"entries": rows}, nil
}
func (a *App) show(p invocation, s *store.Store, v *store.Vault) (any, error) {
	if len(p.Args) == 0 || len(p.Args) > 1 && !p.has("json") {
		return nil, fault.Usage("show requires one reference or --json for multiple")
	}
	out := []object{}
	chosen := map[string]string{}
	for _, ref := range p.Args {
		r, f, err := v.Select(ref, p.value("revision"))
		if err != nil {
			return nil, err
		}
		if id := chosen[r.Entry]; id != "" && id != r.ID {
			return nil, fault.Usage("all fields of an entry must use one revision")
		}
		chosen[r.Entry] = r.ID
		value, err := s.Value(r.Fields[f])
		if err != nil {
			return nil, err
		}
		if !p.has("json") {
			_, err = a.Out.Write(value)
			clear(value)
			return nil, err
		}
		out = append(out, object{"name": r.Name, "id": r.Entry, "revision": r.ID, "field": f, "encoding": "base64", "value": base64.StdEncoding.EncodeToString(value)})
		clear(value)
	}
	if len(out) == 1 {
		return out[0], nil
	}
	return object{"entries": out}, nil
}
