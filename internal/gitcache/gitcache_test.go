package gitcache

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceURL(t *testing.T) {
	protocol := "https"
	GitProtocol = func(string) string { return protocol }
	t.Cleanup(func() { GitProtocol = func(string) string { return "https" } })
	cases := map[string]string{
		"github.com/o/r":         "https://github.com/o/r.git",
		"github.com/o/r.git":     "https://github.com/o/r.git",
		"https://example.com/r":  "https://example.com/r",
		"git@github.com:o/r.git": "git@github.com:o/r.git",
		"/tmp/repo":              "/tmp/repo",
	}
	for source, want := range cases {
		if got := SourceURL(source); got != want {
			t.Errorf("%s: got %s, want %s", source, got, want)
		}
	}
	protocol = "ssh"
	if got := SourceURL("github.com/o/r"); got != "git@github.com:o/r.git" {
		t.Errorf("with gh on ssh: got %s", got)
	}
	if got := SourceURL("https://github.com/o/r"); got != "https://github.com/o/r" {
		t.Errorf("an explicit URL must stay as it is: got %s", got)
	}
}

func TestCheckoutWritesACommitOnce(t *testing.T) {
	source := t.TempDir()
	run := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", source}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "--quiet", "--initial-branch=main")
	os.MkdirAll(filepath.Join(source, "skills", "review"), 0o755)
	os.WriteFile(filepath.Join(source, "skills", "review", "SKILL.md"), []byte("first"), 0o644)
	run("add", ".")
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "--quiet", "-m", "first")
	first := run("rev-parse", "HEAD")
	cache := t.TempDir()

	dir, err := Checkout(cache, source, first)
	if err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "skills", "review", "SKILL.md")); string(content) != "first" {
		t.Fatalf("got %q", content)
	}

	// A commit made after the clone is fetched.
	os.WriteFile(filepath.Join(source, "skills", "review", "SKILL.md"), []byte("second"), 0o644)
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "--quiet", "-am", "second")
	second := run("rev-parse", "HEAD")
	dir2, err := Checkout(cache, source, second)
	if err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir2, "skills", "review", "SKILL.md")); string(content) != "second" {
		t.Fatalf("got %q", content)
	}
	// The first commit stays as it was.
	if again, _ := Checkout(cache, source, first); again != dir {
		t.Fatal("a cached commit was written again")
	}

	if _, err := Checkout(cache, source, "main"); err == nil || !strings.Contains(err.Error(), "full 40-character commit SHA") {
		t.Fatalf("a branch must be refused: %v", err)
	}
	if _, err := Checkout(cache, source, strings.Repeat("a", 40)); err == nil {
		t.Fatal("a commit that does not exist was accepted")
	}
}
