package registry

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaveLoadAddRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "factories.yaml")
	r, err := Load(path, filepath.Join(dir, "cache"))
	if err != nil || len(r.Factories) != 0 {
		t.Fatalf("a missing file must be an empty registry: %v %v", r, err)
	}
	if err := r.Add(Entry{Name: "local", Path: "/work/app/.factory"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Entry{Name: "remote", Source: "github.com/o/r", Path: ".factory", Ref: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Entry{Name: "local", Path: "/other"}); err == nil {
		t.Fatal("a second factory with the same name was accepted")
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}

	again, err := Load(path, filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(again.Names(), ",") != "local,remote" || again.Find("remote").Ref != "main" {
		t.Fatalf("round trip lost entries: %+v", again.Factories)
	}
	if again.Dir(*again.Find("local")) != "/work/app/.factory" {
		t.Fatal("a local entry's directory is its path")
	}
	if again.Dir(*again.Find("remote")) != "" {
		t.Fatal("a git entry never synced has no directory")
	}
	if err := again.Remove("nope"); err == nil {
		t.Fatal("removing an unknown factory worked")
	}
	if err := again.Remove("local"); err != nil || again.Find("local") != nil {
		t.Fatalf("remove: %v", err)
	}
}

func TestUnknownKeysAreRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "factories.yaml")
	os.WriteFile(path, []byte("factories:\n  - name: a\n    pth: /x\n"), 0o644)
	if _, err := Load(path, t.TempDir()); err == nil {
		t.Fatal("a misspelled key was accepted")
	}
}

func TestSyncFollowsTheRefAndKeepsTheLastValidDefinition(t *testing.T) {
	source := newSource(t)
	commit(t, source, "valid one")
	r, _ := Load(filepath.Join(t.TempDir(), "factories.yaml"), t.TempDir())
	entry := Entry{Name: "app", Source: source, Path: ".factory", Ref: "main"}

	changed, err := r.Sync(entry, validate)
	if err != nil || !changed {
		t.Fatalf("first sync: %v %v", changed, err)
	}
	if got := read(t, r.Dir(entry)); got != "valid one" {
		t.Fatalf("got %q", got)
	}
	if changed, err := r.Sync(entry, validate); err != nil || changed {
		t.Fatalf("a sync without new commits changed: %v %v", changed, err)
	}

	commit(t, source, "valid two")
	if changed, err := r.Sync(entry, validate); err != nil || !changed {
		t.Fatalf("second sync: %v %v", changed, err)
	}
	if got := read(t, r.Dir(entry)); got != "valid two" {
		t.Fatalf("the new commit was not used: %q", got)
	}

	commit(t, source, "broken")
	_, err = r.Sync(entry, validate)
	if err == nil || !strings.Contains(err.Error(), "kept") {
		t.Fatalf("an invalid definition must be refused, keeping the old one: %v", err)
	}
	if got := read(t, r.Dir(entry)); got != "valid two" {
		t.Fatalf("the invalid definition replaced the valid one: %q", got)
	}
}

func TestSyncPinnedToACommit(t *testing.T) {
	source := newSource(t)
	sha := commit(t, source, "valid pinned")
	commit(t, source, "valid later")
	r, _ := Load(filepath.Join(t.TempDir(), "factories.yaml"), t.TempDir())
	entry := Entry{Name: "app", Source: source, Path: ".factory", Ref: sha}
	if _, err := r.Sync(entry, validate); err != nil {
		t.Fatal(err)
	}
	if got := read(t, r.Dir(entry)); got != "valid pinned" {
		t.Fatalf("a pinned definition moved: %q", got)
	}
}

func TestResolveSkipsTheFetchWhileFresh(t *testing.T) {
	source := newSource(t)
	commit(t, source, "valid one")
	r, _ := Load(filepath.Join(t.TempDir(), "factories.yaml"), t.TempDir())
	r.FetchEvery = time.Hour
	entry := Entry{Name: "app", Source: source, Path: ".factory"}
	dir, err := r.Resolve(entry, validate, nil)
	if err != nil || read(t, dir) != "valid one" {
		t.Fatalf("first resolve: %q %v", dir, err)
	}
	commit(t, source, "valid two")
	dir, _ = r.Resolve(entry, validate, nil)
	if read(t, dir) != "valid one" {
		t.Fatal("resolve fetched before FetchEvery passed")
	}
	r.FetchEvery = 0
	var warnings []string
	os.RemoveAll(source)
	dir, err = r.Resolve(entry, validate, func(w string) { warnings = append(warnings, w) })
	if err != nil || read(t, dir) != "valid one" || len(warnings) != 1 {
		t.Fatalf("an unreachable source must warn and keep the synced definition: %q %v %v", dir, err, warnings)
	}
}

func validate(dir string) error {
	content, err := os.ReadFile(filepath.Join(dir, "factory.yaml"))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(content), "valid") {
		return errors.New("not valid")
	}
	return nil
}

func newSource(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "--quiet", "--initial-branch=main")
	return dir
}

func commit(t *testing.T, repo, content string) string {
	t.Helper()
	os.MkdirAll(filepath.Join(repo, ".factory"), 0o755)
	if err := os.WriteFile(filepath.Join(repo, ".factory", "factory.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "add", ".")
	run(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "--quiet", "-m", content)
	out, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func read(t *testing.T, dir string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, "factory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// A run, the dashboard and the watch keep the path of the definition they
// loaded: a new commit must not take it away from under them.
func TestAReplacedDefinitionStaysForAWhile(t *testing.T) {
	source := newSource(t)
	commit(t, source, "valid one")
	r, _ := Load(filepath.Join(t.TempDir(), "factories.yaml"), t.TempDir())
	entry := Entry{Name: "app", Source: source, Path: ".factory"}
	if _, err := r.Sync(entry, validate); err != nil {
		t.Fatal(err)
	}
	first := r.Dir(entry)
	commit(t, source, "valid two")
	if changed, err := r.Sync(entry, validate); !changed || err != nil {
		t.Fatalf("second sync: %v %v", changed, err)
	}
	if read(t, first) != "valid one" || read(t, r.Dir(entry)) != "valid two" {
		t.Fatal("the replaced definition went away at once")
	}
	// Once it has been replaced for longer than KeepReplaced, the next
	// change removes it; the current one stays.
	old := time.Now().Add(-KeepReplaced - time.Hour)
	os.Chtimes(filepath.Dir(first), old, old)
	commit(t, source, "valid three")
	r.Sync(entry, validate)
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an old definition stayed: %v", err)
	}
	if read(t, r.Dir(entry)) != "valid three" {
		t.Fatal("the current definition went away")
	}
}
