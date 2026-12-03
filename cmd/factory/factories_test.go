package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/sandbox"
)

func TestInitTemplateIsAValidFactory(t *testing.T) {
	dir := t.TempDir()
	content := fmt.Sprintf(initTemplate, "my-app", "acme", 7, "my-app", "acme", "My_App", "/work/my-app", "main", "my-app", "my-app")
	if err := os.WriteFile(filepath.Join(dir, "factory.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "my-app" || cfg.Repos[0].GitHub != "acme/My_App" || cfg.Sandbox.Repo != "" || len(cfg.Pipeline.Stages) != 4 {
		t.Fatalf("got %+v", cfg)
	}
	if strings.Contains(content, "%!") {
		t.Fatal("a format verb was left in the template")
	}
}

// The runner of factory run must be wired with everything a run needs: a
// missing field fails quietly (the dashboard did not see runs, the agents
// got no skills).
func TestTheRunnerOfFactoryRunIsWired(t *testing.T) {
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	card, _ := cfg.ParseCard("29")
	runner := newRunner(cfg, card)
	if runner.Board == nil || runner.Sandbox == nil || runner.Executor == nil || runner.Publisher == nil || runner.Notify == nil ||
		runner.Track == nil || runner.Skills == nil || runner.Sleep == nil || runner.Settle == 0 {
		t.Fatalf("runner %+v", runner)
	}
	if m, ok := runner.Sandbox.(*sandbox.Manager); !ok || !m.Wait || m.Capacity == nil {
		t.Fatal("factory run must wait for sandbox capacity")
	}
}

func TestHelpAndUnknownFlagsWriteNothing(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, args := range [][]string{{"--help"}, {"init", "--help"}, {"issue", "-h"}, {"help"}} {
		if err := run(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	if err := initCommand([]string{"--nope"}); err == nil || !strings.Contains(err.Error(), "unknown argument") {
		t.Fatalf("init --nope: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("help wrote %v", entries)
	}
}

func TestCheckAndTheDryRunTellWhatACardIsMadeOf(t *testing.T) {
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	got := describeFactory(cfg)
	for _, want := range []string{"repo shop: acme/shop (branch shop-{n}, default)", "repo agent: acme/agent (branch agent-{n})", "columns: todo, refinement,", "labels: precisa: teste,"} {
		if !strings.Contains(got, want) {
			t.Errorf("check lacks %q:\n%s", want, got)
		}
	}
	plan, err := board.PlanIssue(cfg, board.NewIssue{Title: " Fila ", Repo: "agent", Parent: "46", Labels: []string{"factory:go"}})
	if err != nil {
		t.Fatal(err)
	}
	want := "would open \"Fila\" in acme/agent (agent)\n  labels: factory:shop, factory:go\n  column: todo\n  sub-issue of shop-46\n"
	if got := describeIssuePlan(plan, " Fila "); got != want {
		t.Fatalf("got\n%s", got)
	}
}
