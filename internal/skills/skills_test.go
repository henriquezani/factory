package skills

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skill(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\nBody of " + name + ".\n"
}

// external makes a repository with two skills and returns it and its commit.
func external(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	write(t, filepath.Join(repo, ".agents", "skills", "write-product-spec", "SKILL.md"), skill("write-product-spec", "Product specs."))
	write(t, filepath.Join(repo, ".agents", "skills", "write-product-spec", "template.md"), "template")
	write(t, filepath.Join(repo, ".agents", "skills", "review-pr", "SKILL.md"), skill("review-pr", "Reviews."))
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "skills"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	out, _ := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	return repo, strings.TrimSpace(string(out))
}

func names(list []Skill) string {
	var parts []string
	for _, s := range list {
		parts = append(parts, s.Name+"<"+s.From)
	}
	return strings.Join(parts, " ")
}

func TestEachAgentSeesItsOwnSkills(t *testing.T) {
	repo, sha := external(t)
	definition := t.TempDir()
	write(t, filepath.Join(definition, "skills", "conventions", "SKILL.md"), skill("conventions", "Repository conventions."))
	write(t, filepath.Join(definition, "agent-skills", "reviewer", "security", "SKILL.md"), skill("security", "Security checklist."))
	write(t, filepath.Join(definition, "agent-skills", "reviewer", "review-pr", "SKILL.md"), skill("review-pr", "Our review."))
	write(t, filepath.Join(definition, "skills", "refs.yaml"), `
- source: `+repo+`@`+sha+`
  include: [write-product-spec]
  agents: [analyst]
- source: `+repo+`@`+sha+`
  include: [.agents/skills/review-pr]
`)
	cache := t.TempDir()

	analyst, err := For(definition, cache, "analyst")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(analyst); got != "conventions<skills/ review-pr<"+repo+"@"+sha[:12]+" write-product-spec<"+repo+"@"+sha[:12] {
		t.Fatalf("analyst: %s", got)
	}
	if content, _ := os.ReadFile(filepath.Join(analyst[2].Dir, "template.md")); string(content) != "template" {
		t.Fatal("a skill's supporting files are missing")
	}

	reviewer, err := For(definition, cache, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(reviewer); got != "conventions<skills/ review-pr<agent-skills/reviewer/ security<agent-skills/reviewer/" {
		t.Fatalf("reviewer: %s", got)
	}
	if reviewer[1].Description != "Our review." {
		t.Fatal("the agent's own skill must replace the external one of the same name")
	}

	developer, err := For(definition, cache, "developer")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range developer {
		if s.Name == "security" || s.Name == "write-product-spec" {
			t.Fatalf("the developer sees %s", s.Name)
		}
	}
}

func TestBadRefsAndSkills(t *testing.T) {
	repo, sha := external(t)
	agents := []string{"analyst", "reviewer"}
	cases := map[string]struct{ refs, skillPath, skillContent, want string }{
		"branch instead of sha":  {refs: "- source: github.com/o/r@main\n  include: [x]\n", want: "full 40-character commit SHA"},
		"no sha":                 {refs: "- source: github.com/o/r\n  include: [x]\n", want: "must end with @"},
		"nothing included":       {refs: "- source: github.com/o/r@" + sha + "\n", want: "includes no skill"},
		"unknown agent":          {refs: "- source: github.com/o/r@" + sha + "\n  include: [x]\n  agents: [designer]\n", want: `unknown agent "designer"`},
		"misspelled key":         {refs: "- source: github.com/o/r@" + sha + "\n  includes: [x]\n", want: "includes"},
		"agent-skills of nobody": {skillPath: "agent-skills/designer/x/SKILL.md", skillContent: skill("x", "x"), want: "agent-skills/designer: no agent named designer"},
		"name not the folder":    {skillPath: "skills/conventions/SKILL.md", skillContent: skill("convention", "x"), want: "skills/conventions/SKILL.md: its frontmatter must have name: conventions"},
	}
	for name, c := range cases {
		definition := t.TempDir()
		if c.refs != "" {
			write(t, filepath.Join(definition, "skills", "refs.yaml"), c.refs)
		}
		if c.skillPath != "" {
			write(t, filepath.Join(definition, c.skillPath), c.skillContent)
		}
		if problems := strings.Join(Check(definition, agents), "; "); !strings.Contains(problems, c.want) {
			t.Errorf("%s: expected %q in %q", name, c.want, problems)
		}
	}

	definition := t.TempDir()
	write(t, filepath.Join(definition, "skills", "refs.yaml"), "- source: "+repo+"@"+sha+"\n  include: [missing-skill]\n")
	if problems := Check(definition, agents); len(problems) != 0 {
		t.Fatalf("an include is only checked against the repository: %v", problems)
	}
	if _, err := For(definition, t.TempDir(), "analyst"); err == nil || !strings.Contains(err.Error(), `has no skill "missing-skill"`) {
		t.Fatalf("got %v", err)
	}
}
