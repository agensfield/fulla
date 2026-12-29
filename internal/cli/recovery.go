package cli

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/store"
)

func (a *App) migrate(p invocation, dir string) (any, error) {
	if len(p.Args) > 0 || (p.has("vault") && p.value("vault") != "default") {
		return nil, fault.Usage("migrate --source LABEL=DIR [--source LABEL=DIR ...]")
	}
	for _, src := range p.Flags["source"] {
		_, source, _ := strings.Cut(src, "=")
		srcPath, _ := filepath.Abs(source)
		if dir == srcPath || strings.HasPrefix(dir, srcPath+string(os.PathSeparator)) {
			return nil, fault.Usage("migration target must be outside source stores")
		}
	}
	var rows []store.Imported
	build := func(s *store.Store) error {
		var err error
		rows, err = s.Migrate(p.Flags["source"], commandIdentityUI(p))
		return err
	}
	if p.has("dry-run") {
		s, e := store.New()
		if e != nil {
			return nil, e
		}
		if e = build(s); e != nil {
			return nil, e
		}
	} else {
		if e := a.confirm(p, "Create a new Fulla store from these pa sources? [y/N] "); e != nil {
			return nil, e
		}
		if e := store.Create(dir, build); e != nil {
			return nil, e
		}
	}
	a.heading(verb(p, "migration preview", "migration"))
	for i, r := range rows {
		if p.has("dry-run") {
			rows[i].Revision = ""
		}
		suffix := ""
		if r.Conflict {
			suffix = " · conflict " + rows[i].Revision
		}
		a.line("%s  %s%s", r.Name, strings.Join(r.Sources, ", "), suffix)
	}
	return object{"entries": rows, "dry_run": p.has("dry-run")}, nil
}

func (a *App) archive(p invocation, dir string) (any, error) {
	full := strings.HasPrefix(p.Command, "backup ")
	export := strings.HasSuffix(p.Command, " export")
	importing := p.Command == "transfer import"
	restore := p.Command == "backup restore"
	if full && p.has("vault") {
		return nil, fault.Usage("backup covers every local vault")
	}
	var s *store.Store
	var v *store.Vault
	var err error
	if export || importing {
		s, err = store.Open(dir)
		if err != nil {
			return nil, err
		}
		defer s.Close()
		name := p.value("vault")
		if name == "" {
			name = "default"
		}
		v, err = s.Vault(name)
		if err != nil {
			return nil, err
		}
	}
	var report store.Report
	if export {
		out := p.value("output")
		if out == "" || out == "-" && p.has("json") {
			return nil, fault.Usage("use --output PATH or binary --output - without --json")
		}
		refs := p.Args
		if p.has("manifest") {
			b, e := readFile(p.value("manifest"), 1<<20)
			if e != nil || len(refs) > 0 || json.Unmarshal(b, &refs) != nil || len(refs) == 0 {
				return nil, fault.Usage("expected a JSON list of entry names instead of positional names")
			}
		}
		if full && len(refs) > 0 {
			return nil, fault.Usage("use transfer export for selected entries")
		}
		if !full && p.has("all") {
			if len(refs) > 0 {
				return nil, fault.Usage("choose --all or explicit entries")
			}
			for _, r := range v.Heads(false) {
				refs = append(refs, "@"+r.Entry)
			}
		}
		if out != "-" {
			dest, _ := filepath.Abs(out)
			if strings.HasPrefix(dest, dir+string(os.PathSeparator)) {
				return nil, fault.Usage("choose an archive destination outside the store")
			}
		}
		rs, e := exportRecipients(p)
		if e != nil {
			return nil, e
		}
		if full && p.has("recipient") {
			independent := false
			for _, r := range p.Flags["recipient"] {
				if strings.ContainsAny(r, "\n\r") {
					return nil, fault.Usage("one recipient per flag")
				}
				if strings.TrimSpace(r) != s.Key.Recipient().String() && !strings.HasPrefix(strings.TrimSpace(r), "#") {
					independent = true
				}
			}
			if !independent {
				return nil, fault.New("recovery.circular_protection", "choose an independent recovery recipient")
			}
		}
		write := func(w io.Writer) error { report, err = s.Export(w, rs, full, v, refs); return err }
		if out == "-" {
			return nil, write(a.Out)
		}
		err = store.PublishFile(out, write)
	} else {
		if len(p.Args) != 1 {
			return nil, fault.Usage("provide an archive path")
		}
		if p.has("identity") && (p.has("passphrase") || p.has("passphrase-fd")) {
			return nil, fault.Usage("choose one recovery source")
		}
		if restore || importing {
			if err = a.confirm(p, "Restore from encrypted archive? [y/N] "); err != nil {
				return nil, err
			}
		}
		var ids []age.Identity
		switch {
		case p.has("identity"):
			b, e := readFile(p.value("identity"), 4<<20)
			if e != nil {
				return nil, e
			}
			ids, err = crypt.Identities(b, commandIdentityUI(p))
			clear(b)
		case p.has("passphrase") || p.has("passphrase-fd"):
			pass, e := recoveryPassphrase(p, false)
			if e != nil {
				return nil, e
			}
			id, e := age.NewScryptIdentity(pass)
			if e != nil {
				return nil, e
			}
			ids = []age.Identity{id}
		case importing:
			ids = []age.Identity{s.Key}
		default:
			return nil, fault.Interaction("supply --identity PATH, --passphrase, or --passphrase-fd")
		}
		if err != nil {
			return nil, err
		}
		f, e := os.Open(p.Args[0])
		if e != nil {
			return nil, e
		}
		defer f.Close()
		read := func(dst *store.Store) error {
			var e error
			report, e = store.ReadArchive(f, ids, full, dst, v)
			return e
		}
		if restore {
			err = store.Create(dir, read)
		} else {
			err = read(s)
			if err == nil && importing {
				err = s.Commit()
			}
		}
	}
	if err != nil {
		return nil, err
	}
	a.heading(p.Command)
	a.line("Local snapshot · %s", report.Created.UTC().Format(time.RFC3339))
	for _, name := range slices.Sorted(maps.Keys(report.Vaults)) {
		a.line("  %s  %d entries", name, report.Vaults[name])
	}
	if full && export {
		a.line("Offline peers may have newer changes.")
	}
	a.line("%d vaults · %d revisions · %d values", len(report.Vaults), report.Revisions, report.Values)
	return report, nil
}
