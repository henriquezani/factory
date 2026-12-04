package sandbox

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/henriquezani/factory/internal/config"
)

func TestSetEnvReplacesAndAppends(t *testing.T) {
	got := SetEnv("APP_URL=http://localhost\n# comment\nDB=x\n", map[string]string{"APP_URL": "http://localhost:8100", "NEW": "1"})
	if want := "APP_URL=http://localhost:8100\n# comment\nDB=x\nNEW=1\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// newFactory builds a factory with a main repository, a companion one and a
// sandbox whose steps only write files.
func newFactory(t *testing.T) (*config.Config, string) {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"app", "companion"} {
		dir := filepath.Join(root, name)
		git(t, root, "init", "-q", "-b", "master", dir)
		os.WriteFile(filepath.Join(dir, "README"), []byte(name), 0o644)
		os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_URL=http://localhost\nKEEP=1\n"), 0o644)
		os.Mkdir(filepath.Join(dir, "vendor"), 0o755)
		os.WriteFile(filepath.Join(dir, "vendor", "lib"), []byte("lib"), 0o644)
		git(t, dir, "add", "README")
		git(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "start")
	}
	yaml := fmt.Sprintf(`
schemaVersion: v1
name: test
board: {owner: o, project: 1}
repos:
  - {key: app, github: o/app, path: %[1]s/app, branch: "app-{n}", default: true}
  - {key: companion, github: o/companion, path: %[1]s/companion, branch: "companion-{n}"}
sandbox:
  repo: app
  dir: %[1]s/sandboxes
  slots: 1
  portStep: 7
  ports: {APP_PORT: 47100}
  envFile: .env
  env: {APP_URL: "http://localhost:{port:APP_PORT}"}
  copy: [vendor]
  files: [{path: "{dir}/{branch}.txt", content: "slot {slot}"}]
  exec: env FROM_EXEC=1 {tty}
  up: ["echo up > up.log"]
  start: ["echo start > start.log"]
  down: ["false", "echo down > {dir}/down.log"]
  show: ["app http://localhost:{port:APP_PORT}"]
  status: ["echo up {slot}"]
  options:
    companion:
      worktrees: [companion]
      env: {COMPANION: "{worktree:companion}"}
      up: ["echo companion >> up.log"]
`, root)
	path := filepath.Join(root, "factory.yaml")
	os.WriteFile(path, []byte(yaml), 0o644)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, root
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUpListDown(t *testing.T) {
	cfg, root := newFactory(t)
	var out bytes.Buffer
	m := New(cfg)
	m.Out = &out
	card, _ := cfg.ParseCard("3")
	sandboxes := filepath.Join(root, "sandboxes")

	if err := m.Up(card, []string{"companion"}); err != nil {
		t.Fatalf("up: %v\n%s", err, out.String())
	}
	wt := filepath.Join(sandboxes, "app-3")
	env := read(t, filepath.Join(wt, ".env"))
	for _, line := range []string{"APP_URL=http://localhost:47107", "KEEP=1", "APP_PORT=47107", "COMPANION=" + sandboxes + "/app-3-companion"} {
		if !strings.Contains(env, line+"\n") {
			t.Errorf(".env lacks %s:\n%s", line, env)
		}
	}
	if read(t, filepath.Join(wt, "up.log")) != "up\ncompanion\n" || read(t, filepath.Join(wt, "vendor", "lib")) != "lib" {
		t.Error("up steps or copy did not run")
	}
	if read(t, filepath.Join(sandboxes, "app-3.txt")) != "slot 1" {
		t.Error("file not written")
	}
	if _, err := os.Stat(filepath.Join(sandboxes, "app-3-companion", "README")); err != nil {
		t.Error("companion worktree missing")
	}
	worktrees, _ := m.Worktrees(card)
	if worktrees["companion"] != sandboxes+"/app-3-companion" {
		t.Errorf("worktrees %v", worktrees)
	}

	other, _ := cfg.ParseCard("4")
	if err := m.Up(other, nil); err == nil || !strings.Contains(err.Error(), "slot 1: app-3") {
		t.Errorf("expected every slot taken, got %v", err)
	}

	if err := m.Up(card, nil); err != nil {
		t.Fatalf("second up: %v", err)
	}
	if read(t, filepath.Join(wt, "start.log")) != "start\n" {
		t.Error("start steps did not run on the second up")
	}

	out.Reset()
	if err := m.List(); err != nil || !strings.Contains(out.String(), "slot 1: app-3 (--companion)") || !strings.Contains(out.String(), "app http://localhost:47107") {
		t.Errorf("list: %v\n%s", err, out.String())
	}

	if err := m.Down(card, false); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("expected the uncommitted changes to stop down, got %v", err)
	}
	if err := m.Down(card, true); err != nil {
		t.Fatalf("down: %v\n%s", err, out.String())
	}
	if read(t, filepath.Join(sandboxes, "down.log")) != "down\n" {
		t.Error("a failing down step stopped the next one")
	}
	for _, path := range []string{wt, sandboxes + "/app-3-companion", sandboxes + "/app-3.txt", sandboxes + "/slots/1"} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s still exists", path)
		}
	}
	git(t, filepath.Join(root, "app"), "show-ref", "--verify", "refs/heads/app-3")
}

func TestCardsOutsideTheSandboxRepoGetOnlyAWorktree(t *testing.T) {
	cfg, root := newFactory(t)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("companion-5")
	if err := m.Up(card, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "sandboxes", "companion-5", "README")); err != nil {
		t.Fatal("worktree missing")
	}
	if slots, _ := m.Slots(); len(slots) != 0 {
		t.Fatalf("took a slot: %v", slots)
	}
	if err := m.Down(card, false); err != nil {
		t.Fatal(err)
	}
}

func TestInfoDescribesATakenSlot(t *testing.T) {
	cfg, root := newFactory(t)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("3")
	if _, err := m.Info(card); err == nil {
		t.Fatal("a card without a sandbox has no info")
	}
	if err := m.Up(card, []string{"companion"}); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(root, "sandboxes", "app-3")
	os.WriteFile(filepath.Join(wt, "feature.txt"), []byte("x"), 0o644)
	git(t, wt, "add", "feature.txt")
	git(t, wt, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "feature")
	os.WriteFile(filepath.Join(wt, "new.txt"), []byte("x"), 0o644)

	info, err := m.Info(card)
	if err != nil {
		t.Fatal(err)
	}
	if info.Slot != 1 || info.Card != "app-3" || strings.Join(info.Options, ",") != "companion" || info.Path != wt {
		t.Fatalf("info %+v", info)
	}
	if strings.Join(info.Show, "|") != "app http://localhost:47107" || strings.Join(info.Status, "|") != "up 1" {
		t.Fatalf("show %v status %v", info.Show, info.Status)
	}
	if len(info.Worktrees) != 2 || info.Worktrees[0].Repo != "app" || info.Worktrees[0].Ahead != 1 || info.Worktrees[0].Dirty == 0 {
		t.Fatalf("worktrees %+v", info.Worktrees)
	}
	if info.Worktrees[1].Repo != "companion" || info.Worktrees[1].Ahead != 0 || info.Worktrees[1].Dirty != 0 {
		t.Fatalf("companion %+v", info.Worktrees[1])
	}
	dirty, err := m.Dirty(card)
	if err != nil || len(dirty) != 1 || dirty[0] != wt {
		t.Fatalf("dirty %v %v", dirty, err)
	}
	if err := m.Down(card, false); err == nil || !strings.Contains(err.Error(), wt+" has uncommitted changes") {
		t.Fatalf("down must still refuse: %v", err)
	}
}

func TestStatusFailuresAndTimeoutsAreShown(t *testing.T) {
	cfg, _ := newFactory(t)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("3")
	if err := m.Up(card, nil); err != nil {
		t.Fatal(err)
	}
	cfg.Sandbox.Status = []string{"echo partial; exit 3", "sleep 5", "echo after"}
	StatusTimeout = 200 * time.Millisecond
	t.Cleanup(func() { StatusTimeout = 10 * time.Second })
	started := time.Now()
	info, err := m.Info(card)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("the slow command was not interrupted")
	}
	got := strings.Join(info.Status, "|")
	if !strings.Contains(got, "partial|(failed: exit status 3)|") || !strings.Contains(got, `(failed: "sleep 5" took more than 200ms)|after`) {
		t.Fatalf("status %q", got)
	}
}

func TestPrepareThenUpKeepsTheWorktrees(t *testing.T) {
	cfg, root := newFactory(t)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("3")
	sandboxes := filepath.Join(root, "sandboxes")
	wt := filepath.Join(sandboxes, "app-3")

	if err := m.Prepare(card, []string{"companion"}); err != nil {
		t.Fatal(err)
	}
	if level, _ := m.Level(card); level != config.SandboxWorktree {
		t.Fatalf("level %q", level)
	}
	if slots, _ := m.Slots(); len(slots) != 0 {
		t.Fatalf("prepare took a slot: %v", slots)
	}
	worktrees, _ := m.Worktrees(card)
	if len(worktrees) != 2 || worktrees["companion"] != sandboxes+"/app-3-companion" {
		t.Fatalf("worktrees %v", worktrees)
	}
	if _, err := os.Stat(filepath.Join(wt, "up.log")); err == nil {
		t.Fatal("prepare ran the up steps")
	}
	os.WriteFile(filepath.Join(wt, "spec.md"), []byte("x"), 0o644)
	git(t, wt, "add", "spec.md")
	git(t, wt, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "spec")
	if err := m.Prepare(card, nil); err != nil {
		t.Fatalf("a second prepare: %v", err)
	}

	if err := m.Up(card, nil); err != nil {
		t.Fatal(err)
	}
	slots, _ := m.Slots()
	if len(slots) != 1 || strings.Join(slots[1].Options, ",") != "companion" {
		t.Fatalf("slots %+v", slots)
	}
	if read(t, filepath.Join(wt, "spec.md")) != "x" || read(t, filepath.Join(wt, "up.log")) != "up\ncompanion\n" {
		t.Fatal("up did not keep the worktree or did not run its steps")
	}
	if _, err := os.Stat(filepath.Join(sandboxes, "worktrees", "app-3")); err == nil {
		t.Fatal("the options record stayed after up")
	}
	if level, _ := m.Level(card); level != config.SandboxFull {
		t.Fatalf("level %q", level)
	}
	if err := m.Prepare(card, nil); err != nil {
		t.Fatalf("prepare on a full sandbox: %v", err)
	}
	if err := m.Down(card, true); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{wt, sandboxes + "/app-3-companion"} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s still exists", path)
		}
	}
}

func TestDownRemovesAWorktreeOnlySandbox(t *testing.T) {
	cfg, root := newFactory(t)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("3")
	if err := m.Prepare(card, []string{"companion"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Down(card, false); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"app-3", "app-3-companion", "worktrees/app-3"} {
		if _, err := os.Stat(filepath.Join(root, "sandboxes", path)); err == nil {
			t.Errorf("%s still exists", path)
		}
	}
}

func TestASlowUpStepIsStopped(t *testing.T) {
	cfg, _ := newFactory(t)
	cfg.Sandbox.Up = []string{"echo starting the services; sleep 5"}
	cfg.Sandbox.UpTimeout = config.Duration(300 * time.Millisecond)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("3")
	started := time.Now()
	err := m.Up(card, nil)
	if err == nil || !strings.Contains(err.Error(), "took more than 300ms") || !strings.Contains(err.Error(), "Last lines:\nstarting the services") {
		t.Fatalf("got %v", err)
	}
	if time.Since(started) > 4*time.Second {
		t.Fatal("the step was not stopped")
	}
}

func TestTheMachineLimitRefusesOrWaits(t *testing.T) {
	cfg, _ := newFactory(t)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("3")
	used := 2
	m.Capacity = func() (int, int, error) { return used, 2, nil }
	if err := m.Up(card, nil); err == nil || !strings.Contains(err.Error(), "already has 2 of the 2 sandboxes") {
		t.Fatalf("expected a refusal, got %v", err)
	}
	calls := 0
	m.Wait, m.Poll = true, 10*time.Millisecond
	m.Capacity = func() (int, int, error) {
		calls++
		if calls == 3 {
			used = 1
		}
		return used, 2, nil
	}
	if err := m.Up(card, nil); err != nil || calls != 3 {
		t.Fatalf("expected to wait and go on: %v after %d calls", err, calls)
	}
	if !strings.Contains(m.Out.(*bytes.Buffer).String(), "app-3 waits for one to go down") {
		t.Fatal("the wait was not told")
	}
	// A card that already has its slot does not count against the limit.
	m.Capacity = func() (int, int, error) { return 9, 2, nil }
	m.Wait = false
	if err := m.Up(card, nil); err != nil {
		t.Fatalf("starting an existing sandbox: %v", err)
	}
}

func TestChecksRunEveryCommand(t *testing.T) {
	cfg, root := newFactory(t)
	cfg.Sandbox.Checks = []config.Check{
		{Name: "lint", Run: "echo lint ok", Timeout: config.Duration(time.Minute)},
		{Name: "suíte", Run: "echo 2 failed; exit 3", Timeout: config.Duration(time.Minute)},
		{Name: "slow", Run: "sleep 5", Timeout: config.Duration(200 * time.Millisecond)},
		{Name: "slot", Run: "echo slot {slot} port {port:APP_PORT}", Timeout: config.Duration(time.Minute)},
	}
	option := cfg.Sandbox.Options["companion"]
	option.Checks = []config.Check{{Name: "companion", Run: "test -d {worktree:companion} && echo here", Timeout: config.Duration(time.Minute)}}
	cfg.Sandbox.Options["companion"] = option
	cfg.Repo("app").Checks = []config.Check{{Name: "app-own", Run: "echo own", Timeout: config.Duration(time.Minute)}}
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, _ := cfg.ParseCard("3")
	if _, err := m.Checks(card); err == nil || !strings.Contains(err.Error(), "sandbox: full") {
		t.Fatalf("checks without the sandbox: %v", err)
	}
	if err := m.Up(card, []string{"companion"}); err != nil {
		t.Fatal(err)
	}
	results, err := m.Checks(card)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 6 {
		t.Fatalf("results %+v", results)
	}
	lint, suite, slow, slot, companion, own := results[0], results[1], results[2], results[3], results[4], results[5]
	if own.Name != "app-own" || !own.Passed || own.Tail != "own" {
		t.Errorf("the repository's own check comes last: %+v", own)
	}
	if !lint.Passed || lint.Tail != "lint ok" {
		t.Errorf("lint %+v", lint)
	}
	if suite.Passed || suite.Code != 3 || suite.Tail != "2 failed" {
		t.Errorf("suite %+v", suite)
	}
	if slow.Passed || !slow.TimedOut {
		t.Errorf("slow %+v", slow)
	}
	if slot.Tail != "slot 1 port 47107" || !companion.Passed || companion.Tail != "here" {
		t.Errorf("slot %+v companion %+v", slot, companion)
	}
	if read(t, suite.Log) != "2 failed\n" || filepath.Dir(suite.Log) != filepath.Join(root, "sandboxes", "logs") {
		t.Errorf("log %s", suite.Log)
	}
}

// companionCard prepara o worktree de um card de companion, que não é o
// sandbox.repo e por isso não tem vaga.
func companionCard(t *testing.T, cfg *config.Config) (*Manager, config.Card) {
	t.Helper()
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	card, err := cfg.ParseCard("companion-5")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Prepare(card, nil); err != nil {
		t.Fatal(err)
	}
	return m, card
}

func TestChecksOfAnotherRepositoryRunOnlyItsOwn(t *testing.T) {
	cfg, root := newFactory(t)
	cfg.Sandbox.Checks = []config.Check{{Name: "lint", Run: "touch {dir}/sandbox-ran", Timeout: config.Duration(time.Minute)}}
	option := cfg.Sandbox.Options["companion"]
	option.Checks = []config.Check{{Name: "option", Run: "touch {dir}/option-ran", Timeout: config.Duration(time.Minute)}}
	cfg.Sandbox.Options["companion"] = option
	cfg.Repo("companion").Checks = []config.Check{{Name: "testes", Run: "echo {branch} $(pwd)", Timeout: config.Duration(time.Minute)}}
	m, card := companionCard(t, cfg)
	results, err := m.Checks(card)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Name != "testes" || !results[0].Passed {
		t.Fatalf("results %+v", results)
	}
	if want := "companion-5 " + m.Worktree(card); results[0].Tail != want {
		t.Errorf("tail %q, want %q", results[0].Tail, want)
	}
	if filepath.Dir(results[0].Log) != filepath.Join(root, "sandboxes", "logs") {
		t.Errorf("log %s", results[0].Log)
	}
	for _, marker := range []string{"sandbox-ran", "option-ran"} {
		if _, err := os.Stat(filepath.Join(root, "sandboxes", marker)); err == nil {
			t.Errorf("%s: the checks of sandbox.repo ran for a card of companion", marker)
		}
	}
}

func TestARepositoryWithoutChecksRunsNone(t *testing.T) {
	cfg, root := newFactory(t)
	cfg.Sandbox.Checks = []config.Check{{Name: "lint", Run: "touch {dir}/sandbox-ran", Timeout: config.Duration(time.Minute)}}
	m, card := companionCard(t, cfg)
	results, err := m.Checks(card)
	if err != nil || len(results) != 0 {
		t.Fatalf("results %+v err %v", results, err)
	}
	if _, err := os.Stat(filepath.Join(root, "sandboxes", "sandbox-ran")); err == nil {
		t.Error("sandbox.checks ran for a card of companion")
	}
}

func TestChecksWithoutASandboxRepoRunForEveryCard(t *testing.T) {
	cfg, _ := newFactory(t)
	cfg.Sandbox.Repo = ""
	cfg.Sandbox.Checks = []config.Check{{Name: "lint", Run: "echo lint", Timeout: config.Duration(time.Minute)}}
	cfg.Repo("companion").Checks = []config.Check{{Name: "own", Run: "echo own", Timeout: config.Duration(time.Minute)}}
	m, card := companionCard(t, cfg)
	results, err := m.Checks(card)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Name != "lint" || results[1].Name != "own" || !results[0].Passed || !results[1].Passed {
		t.Fatalf("results %+v", results)
	}
}

func TestWaitForAFreeSlotOfTheFactory(t *testing.T) {
	cfg, _ := newFactory(t)
	m := New(cfg)
	m.Out = &bytes.Buffer{}
	first, _ := cfg.ParseCard("3")
	second, _ := cfg.ParseCard("4")
	if err := m.Up(first, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.Up(second, nil); err == nil || !strings.Contains(err.Error(), "slot 1: app-3") {
		t.Fatalf("without Wait, a full factory refuses: %v", err)
	}
	waiting := New(cfg)
	waiting.Out = &bytes.Buffer{}
	waiting.Wait, waiting.Poll = true, 20*time.Millisecond
	done := make(chan error)
	go func() { done <- waiting.Up(second, nil) }()
	time.Sleep(100 * time.Millisecond)
	if err := m.Down(first, true); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting card never got the freed slot")
	}
	if !strings.Contains(waiting.Out.(*bytes.Buffer).String(), "Every slot of test is taken; app-4 waits") {
		t.Fatalf("the wait was not told: %s", waiting.Out)
	}
}

// checkedOutError confere que o Up ou o Prepare parou com a mensagem da branch
// em uso, sem rodar o git worktree add, sem criar o worktree e sem reservar vaga.
func checkedOutError(t *testing.T, m *Manager, out *bytes.Buffer, err error, branch, checkout, worktree string) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	resolved, _ := filepath.EvalSymlinks(checkout)
	if want := "the branch " + branch + " is checked out at "; !strings.Contains(err.Error(), want+checkout+":") && !strings.Contains(err.Error(), want+resolved+":") {
		t.Errorf("error %q does not name %s at %s", err, branch, checkout)
	}
	if !strings.Contains(err.Error(), "git switch master") {
		t.Errorf("error %q does not say what to do", err)
	}
	if strings.Contains(out.String(), "already used by worktree") {
		t.Errorf("git worktree add ran:\n%s", out.String())
	}
	if _, err := os.Stat(worktree); err == nil {
		t.Errorf("%s was created", worktree)
	}
	if slots, _ := m.Slots(); len(slots) != 0 {
		t.Errorf("took a slot: %v", slots)
	}
}

func TestUpStopsWhenTheBranchIsCheckedOutElsewhere(t *testing.T) {
	cfg, root := newFactory(t)
	git(t, filepath.Join(root, "app"), "switch", "-q", "-c", "app-3")
	var out bytes.Buffer
	m := New(cfg)
	m.Out = &out
	card, _ := cfg.ParseCard("3")
	err := m.Up(card, nil)
	checkedOutError(t, m, &out, err, "app-3", filepath.Join(root, "app"), filepath.Join(root, "sandboxes", "app-3"))
}

func TestPrepareStopsWhenTheBranchIsCheckedOutElsewhere(t *testing.T) {
	cfg, root := newFactory(t)
	git(t, filepath.Join(root, "app"), "switch", "-q", "-c", "app-3")
	var out bytes.Buffer
	m := New(cfg)
	m.Out = &out
	card, _ := cfg.ParseCard("3")
	err := m.Prepare(card, nil)
	checkedOutError(t, m, &out, err, "app-3", filepath.Join(root, "app"), filepath.Join(root, "sandboxes", "app-3"))

	git(t, filepath.Join(root, "companion"), "switch", "-q", "-c", "companion-5")
	out.Reset()
	card, _ = cfg.ParseCard("companion-5")
	err = m.Prepare(card, nil)
	checkedOutError(t, m, &out, err, "companion-5", filepath.Join(root, "companion"), filepath.Join(root, "sandboxes", "companion-5"))
}

func TestUpStopsWhenAnOptionBranchIsCheckedOutElsewhere(t *testing.T) {
	cfg, root := newFactory(t)
	git(t, filepath.Join(root, "companion"), "switch", "-q", "-c", "app-3")
	var out bytes.Buffer
	m := New(cfg)
	m.Out = &out
	card, _ := cfg.ParseCard("3")
	err := m.Up(card, []string{"companion"})
	checkedOutError(t, m, &out, err, "app-3", filepath.Join(root, "companion"), filepath.Join(root, "sandboxes", "app-3-companion"))
}

func TestUpChecksOutAnIdleLocalBranch(t *testing.T) {
	cfg, root := newFactory(t)
	git(t, filepath.Join(root, "app"), "branch", "app-3")
	var out bytes.Buffer
	m := New(cfg)
	m.Out = &out
	card, _ := cfg.ParseCard("3")
	if err := m.Up(card, nil); err != nil {
		t.Fatalf("up: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(root, "sandboxes", "app-3", "README")); err != nil {
		t.Fatal("worktree missing")
	}
	if err := m.Down(card, true); err != nil {
		t.Fatal(err)
	}
}
