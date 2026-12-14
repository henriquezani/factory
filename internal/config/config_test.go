package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func loadFactory(t *testing.T) *Config {
	t.Helper()
	cfg, err := Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestTheFactoryConfigLoads(t *testing.T) {
	cfg := loadFactory(t)
	if cfg.Repo("shop") == nil || cfg.Stage("review") == nil {
		t.Fatal("expected the shop repository and the review stage")
	}
	if !strings.HasSuffix(cfg.Sandbox.Dir, "/work/shop-sandboxes") {
		t.Fatalf("sandbox dir not expanded: %s", cfg.Sandbox.Dir)
	}
}

func TestParseCard(t *testing.T) {
	cfg := loadFactory(t)
	cases := map[string]string{
		"29":      "acme/shop#29 shop-29",
		"shop-29": "acme/shop#29 shop-29",
		"agent-4": "acme/agent#4 agent-4",
	}
	for ref, want := range cases {
		card, err := cfg.ParseCard(ref)
		if err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		if got := card.Issue() + " " + card.Branch(); got != want {
			t.Errorf("%s: got %s, want %s", ref, got, want)
		}
	}
	for _, ref := range []string{"", "0", "shop-", "agent-x", "other-3"} {
		if _, err := cfg.ParseCard(ref); err == nil {
			t.Errorf("%q: expected an error", ref)
		}
	}
}

func TestColumnByKeyOrName(t *testing.T) {
	cfg := loadFactory(t)
	if cfg.Column("needs-you").Name != "Needs You" || cfg.Column("needs you").Key != "needs-you" {
		t.Fatal("column lookup by key and name failed")
	}
	if cfg.Column("Testes") != nil {
		t.Fatal("unknown column found")
	}
}

func TestExpand(t *testing.T) {
	vars := Vars{
		Simple: map[string]string{"branch": "shop-29"},
		Keyed:  map[string]map[string]string{"port": {"APP_PORT": "8100"}},
	}
	got, err := vars.Expand("http://localhost:{port:APP_PORT} {branch} ${HOME} {Upper}")
	if err != nil {
		t.Fatal(err)
	}
	if want := "http://localhost:8100 shop-29 ${HOME} {Upper}"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := vars.Expand("{slot} {port:DB}"); err == nil || !strings.Contains(err.Error(), "{slot}, {port:DB}") {
		t.Fatalf("expected both unknown placeholders in the error, got %v", err)
	}
}

// minimal is a valid factory.yaml; the cases below break one thing each.
const minimal = `schemaVersion: v1
name: app
board: {owner: o, project: 1, columns: [{key: x, name: X}]}
repos: [{key: a, github: o/a, path: /a, branch: "a-{n}"}]
pipeline:
  stages:
    - {name: spec, agent: analyst, column: x, next: {spec: build}}
    - {name: build, agent: developer, column: x, next: {build: approved}}
  approved: {column: x, marker: approved}
  needsYou: {column: x, marker: needs-you}
`

func writeFactory(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "factory.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMinimalConfigLoadsFromItsDirectory(t *testing.T) {
	dir := writeFactory(t, minimal)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "app" || cfg.Root != dir || cfg.Path != filepath.Join(dir, "factory.yaml") {
		t.Fatalf("got name %q root %q path %q", cfg.Name, cfg.Root, cfg.Path)
	}
}

func TestInvalidConfigsAreRefused(t *testing.T) {
	cases := []struct{ name, find, replace, want string }{
		{"no schema version", "schemaVersion: v1\n", "", "schemaVersion is missing"},
		{"future schema version", "schemaVersion: v1", "schemaVersion: v9", `"v9" is not one this factory binary reads`},
		{"no name", "name: app\n", "", "name is required"},
		{"bad name", "name: app", "name: My App", "name is required"},
		{"unknown key", "project: 1,", "project: 1, colums: [],", "colums"},
		{"old markers", "project: 1,", "project: 1, markers: [spec],", "board.markers is no longer used"},
		{"branch without n", `branch: "a-{n}"`, "branch: main", "must have {n} once"},
		{"unknown target", "{build: approved}", "{build: nowhere}", `unknown target "nowhere"`},
		{"unknown agent", "agent: developer", "agent: builder", `unknown agent "builder"`},
		{"unreachable stage", "{spec: build}", "{spec: approved}", "pipeline.build: no stage leads to it from where cards start"},
		{"no way out", "{build: approved}", "{build: spec}", "pipeline.spec: no path from it reaches approved"},
		{"stage twice", "- {name: build,", "- {name: spec,", `stage "spec" is declared twice`},
		{"repo check without run", `branch: "a-{n}"}`, `branch: "a-{n}", checks: [{name: lint}]}`, "repos.a.checks: every check needs name and run"},
		{"repo check twice", `branch: "a-{n}"}`, `branch: "a-{n}", checks: [{name: lint, run: x}, {name: lint, run: y}]}`, `repos.a.checks: "lint" is declared twice`},
		{"repo check repeats sandbox.checks", `branch: "a-{n}"}]`, `branch: "a-{n}", checks: [{name: lint, run: x}]}]` + "\nsandbox: {checks: [{name: lint, run: y}]}", `repos.a.checks: "lint" is declared twice`},
		{"repo check repeats an option of sandbox.repo", `branch: "a-{n}"}]`, `branch: "a-{n}", checks: [{name: lint, run: x}]}]` + "\nsandbox: {repo: a, dir: /s, options: {o: {checks: [{name: lint, run: y}]}}}", `repos.a.checks: "lint" is declared twice`},
		{"unknown executor", "name: app\n", "name: app\nexecutor: {provider: gemini}\n", `executor.provider is one of claude, codex, not "gemini"`},
	}
	for _, c := range cases {
		if !strings.Contains(minimal, c.find) {
			t.Fatalf("%s: %q is not in the minimal config", c.name, c.find)
		}
		dir := writeFactory(t, strings.Replace(minimal, c.find, c.replace, 1))
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: expected an error with %q, got %v", c.name, c.want, err)
		}
	}
}

func TestExecutor(t *testing.T) {
	cases := []struct {
		name, yaml string
		want       Executor
	}{
		{"no executor", "", Executor{Provider: "claude", Codex: Codex{Command: "codex", Args: []string{"--sandbox", "workspace-write"}}}},
		{"claude", "executor: {provider: claude}\n", Executor{Provider: "claude", Codex: Codex{Command: "codex", Args: []string{"--sandbox", "workspace-write"}}}},
		{"codex", "executor: {provider: codex}\n", Executor{Provider: "codex", Codex: Codex{Command: "codex", Args: []string{"--sandbox", "workspace-write"}}}},
		{"codex of its own", "executor: {provider: codex, codex: {command: /bin/cx, args: [--sandbox, read-only], model: m}}\n", Executor{Provider: "codex", Codex: Codex{Command: "/bin/cx", Args: []string{"--sandbox", "read-only"}, Model: "m"}}},
		{"no args at all", "executor: {provider: codex, codex: {args: []}}\n", Executor{Provider: "codex", Codex: Codex{Command: "codex", Args: []string{}}}},
		{"codex settings with claude", "executor: {codex: {model: m}}\n", Executor{Provider: "claude", Codex: Codex{Command: "codex", Args: []string{"--sandbox", "workspace-write"}, Model: "m"}}},
	}
	for _, c := range cases {
		cfg, err := Load(writeFactory(t, c.yaml+minimal))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(cfg.Executor, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, cfg.Executor, c.want)
		}
	}
}

func TestRepositoryChecks(t *testing.T) {
	content := strings.Replace(minimal, `repos: [{key: a, github: o/a, path: /a, branch: "a-{n}"}]`, `repos:
  - {key: a, github: o/a, path: /a, branch: "a-{n}", checks: [{name: lint, run: "make lint"}]}
  - {key: b, github: o/b, path: /b, branch: "b-{n}", checks: [{name: lint, run: "make lint"}, {name: test, run: "make test", timeout: 2m}]}
sandbox:
  repo: a
  dir: /s
  checks: [{name: test, run: "make test"}]`, 1)
	cfg, err := Load(writeFactory(t, content))
	if err != nil {
		t.Fatalf("the same name in two repositories, and in a repository out of sandbox.repo, must be accepted: %v", err)
	}
	if got := cfg.Repo("a").Checks[0].Timeout; got != Duration(15*time.Minute) {
		t.Errorf("a check without timeout gets 15m, got %s", time.Duration(got))
	}
	if got := cfg.Repo("b").Checks[1].Timeout; got != Duration(2*time.Minute) {
		t.Errorf("a declared timeout is kept, got %s", time.Duration(got))
	}
}

func TestDefinitionAgentsCount(t *testing.T) {
	dir := writeFactory(t, strings.Replace(minimal, "agent: developer", "agent: builder", 1))
	if err := os.MkdirAll(filepath.Join(dir, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agents", "builder.md"), []byte("---\nname: builder\n---\nBuilds.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err != nil {
		t.Fatalf("an agent of the definition must be accepted: %v", err)
	}
}

func TestMarkersComeFromThePipeline(t *testing.T) {
	cfg := loadFactory(t)
	want := "spec, implementation, review:approved, review:rejected, test:approved, test:rejected, needs-you, approved, pipeline, pr-changes"
	if got := strings.Join(cfg.Markers(), ", "); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestDiscoverWalksUp(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, DefinitionDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, DefinitionDir, "factory.yaml"), []byte(minimal), 0o644); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(root, "app", "Http", "Controllers")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	found, ok := Discover(deep)
	if !ok || found != filepath.Join(root, DefinitionDir, "factory.yaml") {
		t.Fatalf("got %q %v", found, ok)
	}
	if _, ok := Discover(t.TempDir()); ok {
		t.Fatal("found a definition where there is none")
	}
}

func TestPortClashes(t *testing.T) {
	shop := loadFactory(t)
	other, err := Load(writeFactory(t, strings.Replace(minimal, "pipeline:", `sandbox:
  repo: a
  dir: /tmp/s
  slots: 1
  portStep: 10
  ports: {WEB: 8090, DB: 6000}
pipeline:`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	// Shop takes 8000, 8100 and 8200 for APP_PORT: slot 1 of the other
	// factory (8090 + 10) lands on 8100.
	clashes := PortClashes([]*Config{shop, other})
	if len(clashes) != 1 || !strings.Contains(clashes[0], "port 8100: shop APP_PORT (slot 1) and app WEB (slot 1)") {
		t.Fatalf("got %v", clashes)
	}
	if clashes := PortClashes([]*Config{shop}); len(clashes) != 0 {
		t.Fatalf("a factory clashed with itself: %v", clashes)
	}
}

func TestSchema(t *testing.T) {
	data, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	properties := schema["properties"].(map[string]any)
	board := properties["board"].(map[string]any)
	if board["additionalProperties"] != false {
		t.Fatal("unknown keys must be refused")
	}
	if _, ok := board["properties"].(map[string]any)["markers"]; ok {
		t.Fatal("the retired markers key is in the schema")
	}
	repoChecks := properties["repos"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)["checks"].(map[string]any)
	checkKeys := repoChecks["items"].(map[string]any)["properties"].(map[string]any)
	for _, key := range []string{"name", "run", "timeout"} {
		if _, ok := checkKeys[key]; !ok {
			t.Errorf("repos[].checks has no %s: %v", key, checkKeys)
		}
	}
	stages := properties["pipeline"].(map[string]any)["properties"].(map[string]any)["stages"].(map[string]any)
	if stages["type"] != "array" {
		t.Fatalf("stages: %v", stages)
	}
	executor := properties["executor"].(map[string]any)["properties"].(map[string]any)
	if enum := executor["provider"].(map[string]any)["enum"]; !reflect.DeepEqual(enum, []any{"claude", "codex"}) {
		t.Errorf("executor.provider: enum %v", enum)
	}
	codex := executor["codex"].(map[string]any)["properties"].(map[string]any)
	for _, key := range []string{"command", "args", "model"} {
		if _, ok := codex[key]; !ok {
			t.Errorf("executor.codex has no %s: %v", key, codex)
		}
	}
}
