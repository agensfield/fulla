package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agensfield/fulla/internal/store"
)

type fixture struct {
	t   *testing.T
	dir string
}

func setup(t *testing.T) fixture {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("FULLA_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", root)
	return fixture{t, filepath.Join(root, "db")}
}
func (f fixture) run(status int, input string, args ...string) string {
	f.t.Helper()
	var out, diag bytes.Buffer
	a := App{In: strings.NewReader(input), Out: &out, Err: &diag}
	if code := a.Main(append([]string{"--store", f.dir, "--non-interactive"}, args...)); code != status {
		f.t.Fatalf("%v: exit %d, want %d: %q %q", args, code, status, out.String(), diag.String())
	}
	return out.String()
}
func TestOneCatalogPublication(t *testing.T) {
	f := setup(t)
	f.run(0, "", "init", "-y")
	data := "binary\x00\xff\n"
	f.run(0, data, "add", "team/token", "--stdin", "--description", "publish job")
	var result struct {
		Data struct {
			Entries []struct{ ID, Revision string }
		}
	}
	if err := json.Unmarshal([]byte(f.run(0, "", "search", "publish", "--json")), &result); err != nil {
		t.Fatal(err)
	}
	item := result.Data.Entries[0]
	ref := "@" + item.ID[:8]
	before, _ := os.ReadFile(filepath.Join(f.dir, "catalog.age"))
	f.run(1, "", "move", "team/token", "new", "missing", "other")
	after, _ := os.ReadFile(filepath.Join(f.dir, "catalog.age"))
	if !bytes.Equal(before, after) {
		t.Fatal("partial batch")
	}
	f.run(0, "", "mv", ref, "new")
	f.run(0, "second", "edit", ref, "--stdin")
	f.run(0, "", "rm", "new", "--yes")
	f.run(1, "", "show", ref)
	f.run(0, "", "history", "restore", ref, "--revision", item.Revision, "--yes")
	if f.run(0, "", "show", "new") != data {
		t.Fatal("restore changed bytes")
	}
	a, err := store.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	f.run(0, "another", "add", "another", "--stdin")
	if a.Commit() == nil {
		t.Fatal("stale catalog overwrote concurrent write")
	}
}
func TestStructuredRun(t *testing.T) {
	f := setup(t)
	f.run(0, "", "init", "--yes")
	file := filepath.Join(filepath.Dir(f.dir), "card")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	f.run(0, "", "add", "ci", "--field-file", "user="+file, "--field-file", "password="+file, "--map", "DEMO=user")
	f.run(2, "", "show", "ci")
	if r := f.run(0, "", "run", "-i", "ci", "--dry-run", "--json"); !strings.Contains(r, "DEMO") || strings.Contains(r, "fixture") {
		t.Fatal(r)
	}
	f.run(2, "", "run", "-i", "ci", "--env", "DEMO=ci::password", "--dry-run")
	marker := filepath.Join(filepath.Dir(f.dir), "marker")
	f.run(23, "", "run", "-i", "ci", "--fd", "3=ci::password", "--file", "PRIVATE=ci::user", "--input", "ci::user", "--", "sh", "-ec", `test "$DEMO" = fixture
 test "$(cat <&3)" = fixture
 test "$(cat)" = fixture
 test "$(cat "$PRIVATE")" = fixture
 printf %s "$PRIVATE" > "$1"
 exit 23`, "child", marker)
	name, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(string(name)); !os.IsNotExist(err) {
		t.Fatal("private file not removed")
	}
	f.run(0, "", "move", "ci::user", "ci::login")
	if !strings.Contains(f.run(0, "", "run", "-i", "ci", "-n", "-j"), `"field":"login"`) {
		t.Fatal("mapping lost on rename")
	}
	f.run(0, "", "remove", "ci::login", "-y")
	f.run(2, "", "run", "-i", "ci", "-n")
	f.run(2, "", "remove", "ci::password", "-y")
	if f.run(0, "", "show", "ci") != "fixture" {
		t.Fatal("removed last field")
	}
}
func TestNoHistory(t *testing.T) {
	f := setup(t)
	f.run(0, "", "init", "--no-history", "-y")
	f.run(0, "old", "add", "demo", "--stdin")
	f.run(0, "", "remove", "demo", "-y")
	files, _ := filepath.Glob(filepath.Join(f.dir, "*.age"))
	if len(files) != 1 {
		t.Fatal(files)
	}
}
