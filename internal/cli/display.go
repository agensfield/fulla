package cli

import (
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strconv"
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
			a.line("  --sync -y applies changes, including deletions, before launch.")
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
			a.line("\n  fulla sync status shows outbound and inbound confirmation needs.")
			a.line("  -n previews both directions. -y applies changes including deletions.")
			a.line("  --history releases older values from before peer enrollment.")
		case "resolve":
			a.line("\n  Copy heads and the chosen revision from history list NAME --json.")
		}
	} else {
		a.line("\n  Agents    %s   or  fulla --skill", a.ink(222, "fulla docs agents"))
		a.line("\n  %s     init  add  edit  show  copy  list  search  info", a.ink(80, "daily"))
		a.line("  %s    move  remove  batch  history  resolve  run", a.ink(80, "change"))
		a.line("  %s     vault  identity  peer  sync  status  doctor", a.ink(80, "fleet"))
		a.line("  %s     migrate  backup  transfer  completion  version", a.ink(80, "tools"))
		a.line("\n  fulla add ci/token --stdin\n  fulla search deploy\n  fulla run -i ci/publish --dry-run\n  fulla run --env TOKEN=ci/token -- ./deploy")
	}
	a.line("\n  --vault NAME  --store DIR  --config PATH  --json  --non-interactive  --yes")
}

var usage = map[string]string{
	"docs": "agents   Print the built-in agent workflow guide",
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
	"batch": "MANIFEST.json [--dry-run]", "move": "OLD NEW [OLD NEW ...]", "search": "[TEXT...] [--tag TAG] [--limit N] [--all-vaults]", "remove": "NAME...", "info": "NAME | @ID",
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
			a.heading(vault + "  /  history")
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
				color := 110
				if v.IsHead(r) {
					color = 80
				}
				if r.Deleted || v.Conflict(r) {
					color = 209
				}
				a.line("%s  %-9s  %s%s", a.ink(color, r.ID[:10]), when, r.Name, a.ink(color, suffix))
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
		if len(r.Env) > 0 && !r.Deleted {
			a.line("Preview   fulla --vault %s run -i %s -n", vault, v.Short(r.Entry))
		}
		row := metadata(v, r)
		row["vault"] = vault
		return row, nil
	}
	return a.discover(p, s, vault)
}
func (a *App) discover(p invocation, s *store.Store, vault string) (any, error) {
	names := []string{vault}
	if p.has("all-vaults") {
		names = slices.Sorted(maps.Keys(s.Vaults))
	}
	limit := 0
	if p.has("limit") {
		n, e := strconv.Atoi(p.value("limit"))
		if e != nil || n < 1 {
			return nil, fault.Usage("--limit requires a positive integer")
		}
		limit = n
	}
	type match struct {
		vault string
		r     *store.Revision
		rank  int
	}
	var hits []match
	query := strings.ToLower(strings.Join(p.Args, " "))
	terms := strings.Fields(query)
	for _, name := range names {
	next:
		for _, r := range s.Vaults[name].Heads(false) {
			if p.has("service") && !strings.EqualFold(r.Service, p.value("service")) {
				continue
			}
			for _, t := range p.Flags["tag"] {
				if !slices.Contains(r.Tags, t) {
					continue next
				}
			}
			rank := 0
			if len(terms) > 0 {
				key := strings.ToLower(r.Name)
				fields := slices.Sorted(maps.Keys(r.Fields))
				text := strings.ToLower(strings.Join([]string{key, r.Description, r.Service, strings.Join(r.Tags, " "), strings.Join(fields, " ")}, " "))
				for _, term := range terms {
					if !strings.Contains(text, term) {
						continue next
					}
				}
				if p.Command == "search" {
					switch {
					case key == query:
						rank = 4
					case strings.HasSuffix(key, "/"+query):
						rank = 3
					case strings.HasPrefix(key, query):
						rank = 2
					case strings.Contains(key, query):
						rank = 1
					}
				}
			}
			hits = append(hits, match{name, r, rank})
		}
	}
	slices.SortStableFunc(hits, func(a, b match) int { return b.rank - a.rank })
	total := len(hits)
	if limit > 0 && limit < total {
		hits = hits[:limit]
	}
	if p.Command == "search" && total > 0 {
		a.heading(fmt.Sprintf("search  /  %d of %d", len(hits), total))
	}
	rows := make([]object, 0, len(hits))
	for _, hit := range hits {
		r := hit.r
		v := s.Vaults[hit.vault]
		if p.has("json") {
			row := metadata(v, r)
			row["vault"] = hit.vault
			rows = append(rows, row)
			continue
		}
		title := r.Name
		if p.has("all-vaults") {
			title = hit.vault + " / " + title
		}
		if v.Conflict(r) {
			title += "  " + a.ink(209, "conflict "+r.ID[:8])
		}
		if p.Command == "list" {
			a.line("%s", title)
			continue
		}
		detail := r.Description
		if detail == "" {
			detail = r.Service
		}
		if detail == "" {
			detail = strings.Join(r.Tags, " · ")
		}
		short := a.ink(80, v.Short(r.Entry))
		if a.width < 64 || utf8.RuneCountInString(title) > 26 || utf8.RuneCountInString(detail)+40 > a.width {
			a.line("%s  %s", short, title)
			if detail != "" {
				a.line("  %s", a.ink(110, detail))
			}
		} else {
			a.line("%s  %-26s  %s", short, title, a.ink(110, detail))
		}
	}
	if total == 0 && p.Command == "search" {
		a.line("No matches. Try --all-vaults or a shorter phrase.")
	}
	return object{"entries": rows, "total": total}, nil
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
