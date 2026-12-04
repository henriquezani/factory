package pipeline

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/sandbox"
)

func TestEachStageGetsTheSandboxItNeeds(t *testing.T) {
	runner, _, _ := newRunner(t, &fakeBoard{}, "spec", "implementation", "review:rejected", "implementation", "review:approved", "test:approved")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	box := runner.Sandbox.(*fakeSandbox)
	// spec and review only prepare worktrees; the first full stage brings the
	// sandbox up once; the tester gets the checks.
	if got := strings.Join(box.calls, " "); got != "prepare up prepare prepare checks" {
		t.Fatalf("calls %s", got)
	}
}

func TestACardStoppingAtTheSpecNeverStartsTheServices(t *testing.T) {
	runner, _, _ := newRunner(t, &fakeBoard{}, "needs-you decisão")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if box := runner.Sandbox.(*fakeSandbox); box.up != 0 || strings.Join(box.calls, " ") != "prepare" {
		t.Fatalf("calls %v", box.calls)
	}
}

func TestTheTesterGetsTheChecks(t *testing.T) {
	b := &fakeBoard{comments: comments("spec", "implementation", "review:approved")}
	runner, _, _ := newRunner(t, b, "test:rejected", "implementation", "review:approved", "test:approved")
	box := runner.Sandbox.(*fakeSandbox)
	box.checks = []sandbox.CheckResult{
		{Name: "lint", Command: "composer lint:check", Passed: true, Duration: 12 * time.Second},
		{Name: "suíte", Command: "php artisan test", Code: 1, Duration: 3 * time.Minute, Tail: "FAILED  Tests\\QueueTest > it waits", Log: "/logs/shop-29-check-suíte.log"},
	}
	var prompts []string
	var got [][]sandbox.CheckResult
	inner := runner.Executor
	runner.Executor = ExecutorFunc(func(run AgentRun) (AgentResult, error) {
		if run.Stage.Name == "test" {
			prompts = append(prompts, run.Prompt)
			got = append(got, run.Checks)
		}
		return inner.Run(run)
	})
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 2 || len(got[0]) != 2 {
		t.Fatalf("test sessions %d, checks %v", len(prompts), got)
	}
	for _, want := range []string{"# Checks the factory ran", "| lint | ✓ passed | 12s |", "| suíte | ✗ failed (exit 1) | 3m0s |", "Command: `php artisan test`", "/logs/shop-29-check-suíte.log", "it waits"} {
		if !strings.Contains(prompts[0], want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Count(strings.Join(box.calls, " "), "checks") != 2 {
		t.Fatalf("the checks must run before each test session: %v", box.calls)
	}
}

func TestAStageWithChecksButNoneDeclared(t *testing.T) {
	cfg := loadConfig(t)
	prompt := Prompt(cfg, card(t, cfg), board.Issue{Title: "t"}, *cfg.Stage("test"), nil, nil, nil)
	if !strings.Contains(prompt, "declares no checks (sandbox.checks or repos[].checks)") {
		t.Fatalf("prompt:\n%s", prompt)
	}
}

func TestKeepOnFailureFalseTakesTheSandboxDown(t *testing.T) {
	runner, _, _ := newRunner(t, &fakeBoard{})
	keep := false
	runner.Config.Sandbox.KeepOnFailure = &keep
	runner.Executor = ExecutorFunc(func(AgentRun) (AgentResult, error) { return AgentResult{}, errors.New("boom") })
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if runner.Sandbox.(*fakeSandbox).down != 1 {
		t.Fatal("an error with keepOnFailure: false must take the sandbox down")
	}

	runner, _, _ = newRunner(t, &fakeBoard{}, "needs-you decisão")
	runner.Config.Sandbox.KeepOnFailure = &keep
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if runner.Sandbox.(*fakeSandbox).down != 0 {
		t.Fatal("a question is not a failure: the sandbox stays")
	}

	runner, _, _ = newRunner(t, &fakeBoard{})
	runner.Executor = ExecutorFunc(func(AgentRun) (AgentResult, error) { return AgentResult{}, errors.New("boom") })
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if runner.Sandbox.(*fakeSandbox).down != 0 {
		t.Fatal("keepOnFailure is true by default")
	}
}
