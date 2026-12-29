package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/agensfield/fulla/internal/config"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
	"github.com/agensfield/fulla/internal/store"
)

// A batch is a list of ordinary argument arrays. No shell, second parser,
// implicit upsert or separate batch write path.
func mutations(p invocation) ([]invocation, error) {
	if p.Command == "batch" {
		if len(p.Args) != 1 {
			return nil, fault.Usage("batch requires a JSON file of argument arrays")
		}
		f, err := os.Open(p.Args[0])
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var args [][]string
		b, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		if err != nil || len(b) > 1<<20 || json.Unmarshal(b, &args) != nil || len(args) == 0 {
			return nil, fault.Usage("expected a nonempty array of argument arrays")
		}
		var result []invocation
		for _, argv := range args {
			q, err := parse(argv)
			if err != nil {
				return nil, err
			}
			if !words("add edit move remove")[q.Command] || len(q.Tail) > 0 {
				return nil, fault.Usage("batch supports add, edit, move and remove")
			}
			for _, k := range []string{"config", "store", "vault", "json", "help", "version", "yes", "dry-run"} {
				if q.has(k) {
					return nil, fault.Usage("place global options on batch")
				}
			}
			if err = q.allow(strings.Fields(options[q.Command])...); err != nil {
				return nil, err
			}
			q.Flags["non-interactive"] = []string{"true"}
			actions, err := mutations(q)
			if err != nil {
				return nil, err
			}
			result = append(result, actions...)
		}
		return result, nil
	}
	step := 1
	if p.Command == "move" {
		step = 2
	}
	if len(p.Args) == 0 || len(p.Args)%step != 0 {
		return nil, fault.Usage("missing entry or move destination")
	}
	count := len(p.Args) / step
	if count > 1 && (p.has("revision") || p.has("field-file") || p.has("field-fd") || p.has("stdin")) {
		return nil, fault.Usage("use a batch for multiple structured writes")
	}
	for _, k := range []string{"from-file", "from-fd"} {
		if p.has(k) && len(p.Flags[k]) != count {
			return nil, fault.Usage("provide one input per entry")
		}
	}
	actions := []invocation{}
	for i := 0; i < count; i++ {
		q := p
		q.Args = p.Args[i*step : (i+1)*step]
		q.Flags = map[string][]string{}
		for k, x := range p.Flags {
			if k == "from-file" || k == "from-fd" {
				x = x[i : i+1]
			}
			q.Flags[k] = x
		}
		if count > 1 {
			q.Flags["non-interactive"] = []string{"true"}
		}
		actions = append(actions, q)
	}
	return actions, nil
}
func (a *App) mutate(p invocation, c *config.Resolved, s *store.Store, v *store.Vault) (any, error) {
	ops, err := mutations(p)
	if err != nil {
		return nil, err
	}
	dry := p.has("dry-run")
	destructive := false
	for _, op := range ops {
		if op.Command == "remove" || op.Command == "history restore" || op.Command == "resolve" {
			destructive = true
		}
	}
	if destructive && !dry {
		if err := a.confirm(p, fmt.Sprintf("Apply %d changes including removal, restore or resolution? [y/N] ", len(ops))); err != nil {
			return nil, err
		}
	}
	rows := []object{}
	var edits []*store.Revision
	used := map[string]bool{}
	for i, op := range ops {
		r, e := a.change(op, c, s, v, dry, used)
		if e != nil {
			if problem, ok := e.(*fault.Error); ok {
				problem.Details["index"] = i
			}
			return nil, e
		}
		action := map[string]string{"add": "Added", "edit": "Edited", "remove": "Removed", "move": "Moved", "resolve": "Resolved", "history restore": "Restored"}[op.Command]
		label := r.Name
		if op.Command == "remove" || op.Command == "move" {
			label = op.Args[0]
			if op.Command == "move" {
				label += " → " + op.Args[1]
			}
		}
		a.line("%s %s", verb(p, "Would "+op.Command, action), label)
		row := object{"action": op.Command, "name": r.Name, "reference": op.Args[0]}
		if op.Command == "move" {
			row["destination"] = op.Args[1]
		}
		if !dry {
			row["id"] = r.Entry
			row["revision"] = r.ID
		}
		rows = append(rows, row)
		edits = append(edits, r)
	}
	if !dry {
		if err = s.CommitEntries(v, edits); err != nil {
			return nil, err
		}
	}
	return object{"changes": rows, "dry_run": dry, "applied": !dry}, nil
}
func (a *App) change(p invocation, c *config.Resolved, s *store.Store, v *store.Vault, dry bool, used map[string]bool) (*store.Revision, error) {
	ref := p.Args[0]
	field := ""
	if p.Command == "edit" || p.Command == "remove" || p.Command == "move" {
		var has bool
		ref, field, has = strings.Cut(ref, "::")
		if has && field == "" {
			return nil, fault.Usage("empty field")
		}
	}
	var old *store.Revision
	var err error
	if p.Command == "add" {
		if strings.HasPrefix(ref, "@") || strings.Contains(ref, "::") {
			return nil, fault.Usage("reserved entry syntax")
		}
		if err = v.Available(ref, ""); err != nil {
			return nil, err
		}
	} else {
		restore := p.Command == "history restore" || p.Command == "resolve"
		if restore && !p.has("revision") {
			return nil, fault.Usage("specify --revision ID")
		}
		old, err = v.Lookup(ref, p.value("revision"), restore)
		if err != nil {
			return nil, err
		}
		heads := strings.Split(p.value("heads"), ",")
		slices.Sort(heads)
		if p.Command == "resolve" && strings.Join(heads, ",") != v.Expected(old.Entry) {
			e := fault.New("entry.stale", "review history and provide --heads with the current revision IDs")
			e.Details["heads"] = v.Expected(old.Entry)
			return nil, e
		}
		if p.Command == "resolve" && (!v.IsHead(old) || !v.Conflict(old)) {
			return nil, fault.Usage("select a conflicting head revision")
		}
		if p.Command == "history restore" && old.Deleted {
			return nil, fault.Usage("choose a revision with values")
		}
		if restore && !old.Deleted && len(old.Fields) == 0 {
			return nil, fault.New("history.unavailable", "historical values not retained")
		}
		if restore && !old.Deleted {
			for _, id := range old.Fields {
				if !dry {
					b, e := s.Value(id)
					if e != nil {
						return nil, e
					}
					clear(b)
				}
			}
		}
	}
	r := store.Fork(old)
	if field != "" && (p.Command == "move" || p.Command == "remove") {
		id, ok := r.Fields[field]
		if !ok {
			return nil, fault.New("field.not_found", "field not found")
		}
		replacement := ""
		if p.Command == "move" {
			target, f, has := strings.Cut(p.Args[1], "::")
			if !has || target != ref || f == "" {
				return nil, fault.Usage("rename fields within one entry using ENTRY::OLD ENTRY::NEW")
			}
			if _, exists := r.Fields[f]; exists {
				return nil, fault.New("field.exists", "field already exists")
			}
			replacement = f
			r.Fields[f] = id
		} else if len(r.Fields) == 1 {
			return nil, fault.Usage("remove the entire entry explicitly to delete its last field")
		}
		delete(r.Fields, field)
		for k, f := range r.Env {
			if f == field {
				if replacement == "" {
					delete(r.Env, k)
				} else {
					r.Env[k] = replacement
				}
			}
		}
		return r, v.Append(r, s.Device)
	}
	switch p.Command {
	case "resolve":
		if p.has("as") {
			r.Name = p.value("as")
			if old.Deleted || strings.HasPrefix(r.Name, "@") || strings.Contains(r.Name, "::") {
				return nil, fault.Usage("choose an unambiguous new name for a live revision")
			}
		}
	case "history restore":
		current, e := v.Lookup("@"+old.Entry, "", true)
		if e != nil {
			return nil, e
		}
		r.Name = current.Name
	case "remove":
		r.Deleted = true
	case "move":
		r.Name = p.Args[1]
		if strings.HasPrefix(r.Name, "@") || strings.Contains(r.Name, "::") {
			return nil, fault.Usage("reserved entry syntax")
		}
	case "add", "edit":
		if old == nil {
			r.Name = ref
		}
		if err = a.fill(p, c, s, r, field, dry, used); err != nil {
			return nil, err
		}
	}
	if err = v.Append(r, s.Device); err != nil {
		return nil, err
	}
	return r, nil
}
func (a *App) fill(p invocation, c *config.Resolved, s *store.Store, r *store.Revision, field string, dry bool, used map[string]bool) error {
	if p.has("tag") {
		r.Tags = p.Flags["tag"]
	}
	if p.has("description") {
		r.Description = p.value("description")
	}
	if p.has("service") {
		r.Service = p.value("service")
	}
	if p.has("map") {
		r.Env = map[string]string{}
		for _, mapping := range p.Flags["map"] {
			name, f, ok := strings.Cut(mapping, "=")
			if !ok || !config.EnvName(name) || f == "" || r.Env[name] != "" {
				return fault.Usage("expected unique --map ENV=FIELD")
			}
			r.Env[name] = f
		}
	}
	type source struct{ field, kind, arg string }
	var sources []source
	for _, kind := range []string{"field-file", "field-fd"} {
		for _, item := range p.Flags[kind] {
			f, arg, ok := strings.Cut(item, "=")
			if !ok || arg == "" || f == "" {
				return fault.Usage("use FIELD=SOURCE")
			}
			sources = append(sources, source{f, kind, arg})
		}
	}
	scalar := p.has("stdin") || p.has("from-file") || p.has("from-fd") || p.has("generate")
	if (p.has("alphabet") || p.has("length")) && !p.has("generate") {
		return fault.Usage("generation settings require --generate")
	}
	if len(sources) > 0 && (field != "" || scalar) {
		return fault.Usage("choose scalar or named field inputs")
	}
	if len(sources) == 0 {
		metadataOnly := p.has("tag") || p.has("description") || p.has("service") || p.has("map")
		if p.Command == "edit" && field == "" && !scalar && metadataOnly {
			return nil
		}
		if field == "" {
			field = "value"
			if len(r.Fields) > 1 {
				return fault.Usage("use name::field or --field-file")
			}
			for f := range r.Fields {
				field = f
			}
		} else if r.Fields[field] == "" {
			return fault.New("field.not_found", "field not found")
		}
		if (p.has("from-file") && (p.has("from-fd") || p.has("generate") || p.has("stdin"))) || (p.has("from-fd") && (p.has("stdin") || p.has("generate"))) || (p.has("stdin") && p.has("generate")) {
			return fault.Usage("choose one source")
		}
		kind, arg := "", ""
		if p.has("from-file") {
			kind = "field-file"
			arg = p.value("from-file")
		}
		if p.has("from-fd") {
			kind = "field-fd"
			arg = p.value("from-fd")
		}
		if !scalar && (p.has("json") || p.has("non-interactive")) {
			return fault.Interaction("choose an explicit input")
		}
		sources = append(sources, source{field, kind, arg})
	}
	seen := map[string]bool{}
	for _, src := range sources {
		if seen[src.field] {
			return fault.Usage("duplicate field")
		}
		seen[src.field] = true
		fd := src.arg
		if p.has("stdin") {
			fd = "0"
		}
		if src.kind == "field-fd" || p.has("stdin") {
			n, e := strconv.Atoi(fd)
			if e != nil || n < 0 || n == 1 || n == 2 || strconv.Itoa(n) != fd {
				return fault.Usage("invalid inherited descriptor")
			}
			if src.kind == "field-fd" {
				if flags, err := unix.FcntlInt(uintptr(n), unix.F_GETFL, 0); err != nil || flags&unix.O_ACCMODE == unix.O_WRONLY {
					return fault.Usage("provide a readable descriptor")
				}
			}
			if used[fd] {
				return fault.Usage("descriptor already used")
			}
			used[fd] = true
		}
		if dry {
			if src.kind == "field-file" {
				if err := checkFile(src.arg, crypt.MaxEntryBytes); err != nil {
					return err
				}
			}
			if p.has("generate") {
				if _, e := a.input(p, c); e != nil {
					return e
				}
			}
			r.Fields[src.field] = store.ID()
			continue
		}
		var b []byte
		var err error
		switch src.kind {
		case "field-file":
			b, err = readFile(src.arg, crypt.MaxEntryBytes)
		case "field-fd":
			q := p
			q.Flags = map[string][]string{"from-fd": {src.arg}}
			b, err = a.input(q, c)
		default:
			if scalar {
				b, err = a.input(p, c)
			} else {
				var original []byte
				if id := r.Fields[src.field]; id != "" {
					original, err = s.Value(id)
					if err != nil {
						return err
					}
					defer clear(original)
				}
				b, err = a.interactiveInput(p, c, original)
			}
		}
		if err != nil {
			return err
		}
		r.Fields[src.field], err = s.Put(b)
		clear(b)
		if err != nil {
			return err
		}
	}
	return nil
}
func checkFile(file string, limit int64) error {
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return fault.New("input.invalid", "expected a bounded regular file")
	}
	return nil
}
func readFile(file string, limit int64) ([]byte, error) {
	if err := checkFile(file, limit); err != nil {
		return nil, err
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, fault.New("input.failed", "could not read file")
	}
	return b, nil
}
