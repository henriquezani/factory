package pipeline

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/skills"
)

// codexFactory is the shop's factory run by a fake codex: a shell script
// that records its arguments (one per line), its directory, its stdin and
// the SKILL.md files the prompt names, then runs finish, which has the path
// of --output-last-message in $last.
func codexFactory(t *testing.T, finish string) (cfg *config.Config, dir string) {
	t.Helper()
	cfg = loadConfig(t)
	dir = t.TempDir()
	cfg.Root = filepath.Join(dir, "definition")
	write(t, filepath.Join(cfg.Root, "agents", "analyst.md"), "---\nname: analyst\nmodel: opus\n---\nOur analyst.\n")
	cfg.Executor.Provider = config.ProviderCodex
	cfg.Executor.Codex.Command = filepath.Join(dir, "codex")
	write(t, cfg.Executor.Codex.Command, `#!/bin/sh
printf '%s\n' "$@" > '`+dir+`/argv'
pwd > '`+dir+`/cwd'
cat > '`+dir+`/stdin'
while [ $# -gt 0 ]; do
  if [ "$1" = "--output-last-message" ]; then last="$2"; fi
  shift
done
grep -o '/[^`+"`"+` ]*/SKILL.md' '`+dir+`/stdin' | while read -r skill; do cat "$skill"; done > '`+dir+`/skills'
echo '{"type":"turn.completed"}'
`+finish+"\n")
	if err := os.Chmod(cfg.Executor.Codex.Command, 0o755); err != nil {
		t.Fatal(err)
	}
	return cfg, dir
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, elem ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(elem...))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// codexRun is a session of the stage, with the prompt the runner makes.
func codexRun(t *testing.T, cfg *config.Config, stage string, worktrees map[string]string, available ...skills.Skill) AgentRun {
	t.Helper()
	c := card(t, cfg)
	return AgentRun{
		Card: c, Stage: *cfg.Stage(stage), Worktree: worktrees["shop"], Worktrees: worktrees, Skills: available,
		Prompt: Prompt(cfg, c, board.Issue{Title: "t"}, *cfg.Stage(stage), worktrees, nil, available),
	}
}

const codexDone = `printf 'done\nRESULT: spec\n' > "$last"`

func TestCodexAgentRunsInTheCardsWorktrees(t *testing.T) {
	cfg, dir := codexFactory(t, `echo warning >&2; `+codexDone)
	shop, agent := t.TempDir(), t.TempDir()
	logs := filepath.Join(dir, "logs")
	result, err := CodexAgent(cfg, logs).Run(codexRun(t, cfg, "spec", map[string]string{"shop": shop, "agent": agent}))
	if err != nil {
		t.Fatal(err)
	}
	if outcome, _ := ParseResult(result.Text); outcome != "spec" || result.Cost != 0 || result.Elapsed <= 0 {
		t.Fatalf("result %+v", result)
	}
	argv := strings.Split(strings.TrimSpace(read(t, dir, "argv")), "\n")
	last := slices.Index(argv, "--output-last-message")
	if last < 0 || last+1 >= len(argv) {
		t.Fatalf("no --output-last-message in %v", argv)
	}
	argv[last+1] = "<last>"
	want := []string{"exec", "--sandbox", "workspace-write", "--cd", shop, "--add-dir", agent, "--json", "--output-last-message", "<last>", "-"}
	if !slices.Equal(argv, want) {
		t.Fatalf("got  %v\nwant %v", argv, want)
	}
	if cwd := strings.TrimSpace(read(t, dir, "cwd")); cwd != shop {
		t.Fatalf("ran in %s, not in %s", cwd, shop)
	}
	if stdin := read(t, dir, "stdin"); !strings.Contains(stdin, "# Card\n\nshop-29") || !strings.Contains(stdin, "You are the spec stage.") {
		t.Fatalf("stdin:\n%s", stdin)
	}
	if filepath.Dir(result.Log) != logs || !strings.HasSuffix(result.Log, ".jsonl") || !strings.Contains(read(t, result.Log), "turn.completed") {
		t.Fatalf("log %s", result.Log)
	}
	if stderr := read(t, strings.TrimSuffix(result.Log, ".jsonl")+".stderr"); stderr != "warning\n" {
		t.Fatalf("stderr log %q", stderr)
	}

	cfg.Executor.Codex.Args = []string{"--dangerously-bypass-approvals-and-sandbox"}
	if _, err := CodexAgent(cfg, logs).Run(codexRun(t, cfg, "spec", map[string]string{"shop": shop})); err != nil {
		t.Fatal(err)
	}
	if argv := read(t, dir, "argv"); !strings.HasPrefix(argv, "exec\n--dangerously-bypass-approvals-and-sandbox\n--cd\n") || strings.Contains(argv, "workspace-write") || strings.Contains(argv, "--add-dir") {
		t.Fatalf("args of the factory:\n%s", argv)
	}
}

func TestCodexGetsItsAgentAndSkillsInThePrompt(t *testing.T) {
	cfg, dir := codexFactory(t, codexDone)
	skill := filepath.Join(dir, "source", "security")
	write(t, filepath.Join(skill, "SKILL.md"), "---\nname: security\n---\nChecklist.\n")
	worktrees := map[string]string{"shop": t.TempDir()}
	stdinOf := func(stage string, available ...skills.Skill) string {
		t.Helper()
		if _, err := CodexAgent(cfg, filepath.Join(dir, "logs")).Run(codexRun(t, cfg, stage, worktrees, available...)); err != nil {
			t.Fatal(err)
		}
		return read(t, dir, "stdin")
	}

	spec := stdinOf("spec", skills.Skill{Name: "security", Description: "Security checklist.", Dir: skill})
	if !strings.HasPrefix(spec, "# Your role\n\nOur analyst.\n") {
		t.Errorf("the prompt does not start with the definition's analyst:\n%s", spec)
	}
	if !strings.Contains(spec, "- `security` (`") || !strings.Contains(spec, "/security/SKILL.md`): Security checklist.") {
		t.Errorf("the prompt does not list the skill with its path:\n%s", spec)
	}
	if !strings.Contains(read(t, dir, "skills"), "Checklist.") {
		t.Error("the skill's SKILL.md was not there during the session")
	}
	for _, unwanted := range []string{"name: analyst", "model: opus", "factory:security", "Skill tool", "You are the developer", "You are the reviewer", "You are the tester"} {
		if strings.Contains(spec, unwanted) {
			t.Errorf("the prompt has %q:\n%s", unwanted, spec)
		}
	}

	// O desenvolvedor padrão cita a ferramenta Skill, que o Codex não tem.
	developer := stdinOf("implementation")
	if !strings.HasPrefix(developer, "# Your role\n\nYou are the developer") || strings.Contains(developer, "Skill tool") || strings.Contains(developer, "# Skills of this factory") {
		t.Errorf("the developer's prompt:\n%s", developer)
	}
}

func TestCodexModel(t *testing.T) {
	cases := []struct{ name, agent, codex, want string }{
		{"neither", "", "", ""},
		{"the agent's", "sonnet", "", "sonnet"},
		{"codex's", "", "gpt", "gpt"},
		{"codex's over the agent's", "sonnet", "gpt", "gpt"},
	}
	for _, c := range cases {
		cfg, dir := codexFactory(t, codexDone)
		cfg.Agents = map[string]config.AgentSettings{"reviewer": {Model: c.agent}, "analyst": {Model: "other"}}
		cfg.Executor.Codex.Model = c.codex
		if _, err := CodexAgent(cfg, filepath.Join(dir, "logs")).Run(codexRun(t, cfg, "review", map[string]string{"shop": t.TempDir()})); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		argv, got := strings.Split(read(t, dir, "argv"), "\n"), ""
		if i := slices.Index(argv, "--model"); i >= 0 {
			got = argv[i+1]
		}
		if got != c.want {
			t.Errorf("%s: --model %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCodexFailuresKeepTheLog(t *testing.T) {
	cases := []struct {
		name, finish string
		want         []string
	}{
		{"non-zero exit", codexDone + `; echo "not logged in" >&2; exit 3`, []string{"codex exec", "exit code 3", "not logged in"}},
		{"long stderr", `i=0; while [ $i -lt 2000 ]; do echo "line $i" >&2; i=$((i+1)); done; exit 3`, []string{"codex exec", "exit code 3", "line 1999"}},
		{"only events", `echo '{"type":"error","message":"usage limit"}'; exit 1`, []string{"exit code 1", "usage limit"}},
		{"no last message", `echo "stream closed" >&2`, []string{"codex exec", "exit code 0", "no final message", "stream closed"}},
		{"empty last message", `echo > "$last"`, []string{"codex exec", "exit code 0", "no final message"}},
		{"no such command", "", []string{"missing exec", "no such file"}},
	}
	for _, c := range cases {
		cfg, dir := codexFactory(t, c.finish)
		if c.name == "no such command" {
			cfg.Executor.Codex.Command = filepath.Join(dir, "missing")
		}
		result, err := CodexAgent(cfg, filepath.Join(dir, "logs")).Run(codexRun(t, cfg, "spec", map[string]string{"shop": t.TempDir()}))
		if err == nil {
			t.Errorf("%s: expected an error, got %+v", c.name, result)
			continue
		}
		for _, want := range c.want {
			// O runner corta o erro: o que importa tem de sobreviver ao corte.
			if !strings.Contains(trim(err.Error()), want) {
				t.Errorf("%s: the error lacks %q: %v", c.name, want, err)
			}
		}
		if _, err := os.Stat(result.Log); err != nil {
			t.Errorf("%s: no log: %v", c.name, err)
		}
	}
}

func TestACodexFailureStopsInNeedsYou(t *testing.T) {
	for finish, want := range map[string]string{
		`echo "not logged in" >&2; exit 3`: "not logged in",
		`echo "no result" > "$last"`:       "sem a linha RESULT",
		codexDone:                          "não publicou o comentário `spec`",
	} {
		cfg, dir := codexFactory(t, finish)
		b := &fakeBoard{}
		runner, _, _ := newRunner(t, b)
		runner.Config = cfg
		runner.Sandbox = &worktreeSandbox{path: t.TempDir()}
		runner.Executor = CodexAgent(cfg, filepath.Join(dir, "logs"))
		if err := runner.Run(card(t, cfg), Options{}); err != nil {
			t.Fatal(err)
		}
		last := b.comments[len(b.comments)-1]
		if last.Stage != "needs-you" || !strings.Contains(last.Body, want) || CommentReason(last.Body) != "erro" || b.column != "needs-you" {
			t.Errorf("%s: last comment %+v", finish, last)
		}
	}
}

// worktreeSandbox is a fakeSandbox whose worktree exists.
type worktreeSandbox struct {
	fakeSandbox
	path string
}

func (s *worktreeSandbox) Worktrees(config.Card) (map[string]string, error) {
	return map[string]string{"shop": s.path}, nil
}
