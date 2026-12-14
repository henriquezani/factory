package pipeline

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/sandbox"
	"github.com/henriquezani/factory/internal/skills"
)

func loadConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func comments(stages ...string) []board.Comment {
	var list []board.Comment
	for i, stage := range stages {
		list = append(list, board.Comment{Stage: stage, URL: fmt.Sprintf("https://github.com/c/%d", i)})
	}
	return list
}

func TestDecide(t *testing.T) {
	cfg := loadConfig(t)
	cases := []struct {
		name     string
		stages   []string
		want     string
		rejected int
		waiting  bool
		done     bool
	}{
		{"new card", nil, "spec", 0, false, false},
		{"only user comments", []string{"user"}, "spec", 0, false, false},
		{"after the spec", []string{"spec"}, "implementation", 0, false, false},
		{"rejected review", []string{"spec", "implementation", "review:rejected"}, "implementation", 1, false, false},
		{"approved review", []string{"spec", "implementation", "review:rejected", "implementation", "review:approved"}, "test", 1, false, false},
		{"tests approved", []string{"spec", "implementation", "review:approved", "test:approved"}, "approved", 0, false, false},
		{"needs you, no answer", []string{"spec", "needs-you"}, "", 0, true, false},
		{"needs you, answered", []string{"spec", "implementation", "review:rejected", "needs-you", "user"}, "implementation", 0, false, false},
		{"needs you before any stage", []string{"needs-you", "user"}, "spec", 0, false, false},
		{"hardware test answered", []string{"spec", "implementation", "review:approved", "test:approved", "needs-you", "user"}, "approved", 0, false, false},
		{"approved", []string{"spec", "implementation", "review:approved", "test:approved", "approved"}, "", 0, false, true},
	}
	for _, c := range cases {
		decision, err := Decide(cfg, comments(c.stages...), "spec")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if decision.Next != c.want || decision.Rejections != c.rejected || decision.Waiting != c.waiting || decision.Done != c.done {
			t.Errorf("%s: got %+v", c.name, decision)
		}
	}
}

func TestParseResult(t *testing.T) {
	result, ok := ParseResult("Posted.\nRESULT: review:rejected\n\nRESULT: `test:approved hardware`")
	if !ok || result != "test:approved hardware" || Marker(result) != "test:approved" {
		t.Fatalf("got %q %v", result, ok)
	}
	if _, ok := ParseResult("no result here"); ok {
		t.Fatal("found a result in a message without one")
	}
}

// fakeBoard records the factory's moves on an in-memory card.
type fakeBoard struct {
	state    string
	column   string
	comments []board.Comment
	labels   []string
	moves    []string
}

func (b *fakeBoard) Issue(config.Card) (board.Issue, error) {
	state := b.state
	if state == "" {
		state = "OPEN"
	}
	return board.Issue{Title: "Card", State: state, URL: "https://github.com/i/29", Column: b.column}, nil
}

func (b *fakeBoard) Move(_ config.Card, column string) (string, string, error) {
	b.moves = append(b.moves, column)
	b.column = column
	return "", column, nil
}

func (b *fakeBoard) Comment(_ config.Card, marker, body string) (string, error) {
	b.comments = append(b.comments, board.Comment{Stage: marker, Body: body})
	return "url", nil
}

func (b *fakeBoard) Comments(config.Card) ([]board.Comment, error) { return b.comments, nil }

func (b *fakeBoard) Label(_ config.Card, add bool, name string) error {
	if add {
		b.labels = append(b.labels, name)
	} else {
		b.labels = slices.DeleteFunc(b.labels, func(l string) bool { return l == name })
	}
	return nil
}

func (b *fakeBoard) Labels(config.Card) ([]string, error) { return b.labels, nil }

// fakePublisher opens pull requests in memory.
type fakePublisher struct {
	published []string
	prs       []PullRequest
	reviews   []string
}

func (p *fakePublisher) Publish(_ config.Card, _ board.Issue, _ map[string]string, _ []board.Comment, draft bool) ([]string, error) {
	if draft {
		p.published = append(p.published, "draft")
	} else {
		p.published = append(p.published, "ready")
	}
	return []string{"https://github.com/pr/1"}, nil
}

func (p *fakePublisher) PullRequests(config.Card) ([]PullRequest, error) { return p.prs, nil }

func (p *fakePublisher) Review(_ config.Card, body string) (int, error) {
	p.reviews = append(p.reviews, body)
	return 1, nil
}

type fakeSandbox struct {
	up, down int
	calls    []string
	checks   []sandbox.CheckResult
}

func (s *fakeSandbox) Prepare(config.Card, []string) error {
	s.calls = append(s.calls, "prepare")
	return nil
}
func (s *fakeSandbox) Up(config.Card, []string) error {
	s.up++
	s.calls = append(s.calls, "up")
	return nil
}
func (s *fakeSandbox) Down(config.Card, bool) error { s.down++; return nil }
func (s *fakeSandbox) Checks(config.Card) ([]sandbox.CheckResult, error) {
	s.calls = append(s.calls, "checks")
	return s.checks, nil
}
func (s *fakeSandbox) Worktrees(config.Card) (map[string]string, error) {
	return map[string]string{"shop": "/sandboxes/shop-29"}, nil
}

// newRunner returns a runner whose agents answer from results in order and
// post the marker of their result, as real agents do.
func newRunner(t *testing.T, b *fakeBoard, results ...string) (*Runner, *[]string, *[]string) {
	cfg := loadConfig(t)
	var stages, notified []string
	runner := &Runner{
		Config: cfg, Board: b, Sandbox: &fakeSandbox{}, Out: &bytes.Buffer{},
		Executor: ExecutorFunc(func(run AgentRun) (AgentResult, error) {
			stages = append(stages, run.Stage.Name)
			if len(results) == 0 {
				t.Fatalf("no result left for %s", run.Stage.Name)
			}
			result := results[0]
			results = results[1:]
			marker := Marker(result)
			if marker == "needs-you" {
				marker = cfg.Pipeline.NeedsYou.Marker
			}
			b.Comment(run.Card, marker, "body")
			return AgentResult{Text: "done\nRESULT: " + result}, nil
		}),
		Publisher: &fakePublisher{},
		Notify:    func(title, _ string) { notified = append(notified, title) },
		Settle:    time.Second,
		Sleep:     func(time.Duration) {},
	}
	return runner, &stages, &notified
}

func card(t *testing.T, cfg *config.Config) config.Card {
	c, err := cfg.ParseCard("29")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestARejectedCardGoesBackAndEndsApproved(t *testing.T) {
	b := &fakeBoard{}
	runner, stages, _ := newRunner(t, b, "spec", "implementation", "review:rejected", "implementation", "review:approved", "test:approved")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*stages, ","); got != "spec,implementation,review,implementation,review,test" {
		t.Fatalf("stages %s", got)
	}
	last := b.comments[len(b.comments)-1]
	if last.Stage != "approved" || !strings.Contains(last.Body, "https://github.com/pr/1") {
		t.Fatalf("last comment %+v", last)
	}
	if b.column != "Approved" {
		t.Fatalf("column %s", b.column)
	}
}

func TestTheThirdRejectionStopsInNeedsYou(t *testing.T) {
	b := &fakeBoard{comments: comments("spec", "implementation", "review:rejected", "implementation", "review:rejected")}
	runner, _, notified := newRunner(t, b, "implementation", "review:rejected")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	last := b.comments[len(b.comments)-1]
	if last.Stage != "needs-you" || !strings.Contains(last.Body, "rejeitado 3 vezes em review") || CommentReason(last.Body) != "erro" {
		t.Fatalf("last comment %+v", last)
	}
	if b.column != "needs-you" || !slices.Contains(b.labels, "precisa: erro") || len(*notified) != 1 {
		t.Fatalf("column %s labels %v notified %v", b.column, b.labels, *notified)
	}
}

// The limit counts each way on its own: two rejections in review and one
// in test are not three on any way.
func TestLimitsCountEachWayApart(t *testing.T) {
	b := &fakeBoard{comments: comments("spec", "implementation", "review:rejected", "implementation", "test:rejected")}
	runner, stages, _ := newRunner(t, b, "implementation", "review:rejected", "implementation", "review:approved", "test:approved")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if b.column != "Approved" || len(*stages) != 5 {
		t.Fatalf("column %s stages %v", b.column, *stages)
	}
}

func TestAnAgentAskingForADecisionStops(t *testing.T) {
	b := &fakeBoard{}
	runner, stages, _ := newRunner(t, b, "needs-you decisão")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if len(*stages) != 1 || b.column != "needs-you" || !slices.Contains(b.labels, "precisa: decisão") {
		t.Fatalf("stages %v column %s labels %v", *stages, b.column, b.labels)
	}
	if n := len(b.comments); n != 2 || b.comments[0].Stage != "pipeline" {
		t.Fatalf("expected the pipeline comment and the agent's needs-you, got %+v", b.comments)
	}
}

func TestHardwareTestsWaitForTheUserThenApprove(t *testing.T) {
	b := &fakeBoard{comments: comments("spec", "implementation", "review:approved")}
	runner, _, _ := newRunner(t, b, "test:approved hardware")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if b.column != "needs-you" || !slices.Contains(b.labels, "precisa: teste") {
		t.Fatalf("column %s labels %v", b.column, b.labels)
	}
	// O caminho vem da esteira padrão: o shop não o declara.
	last := b.comments[len(b.comments)-1]
	if last.Stage != "needs-you" || !strings.Contains(last.Body, needsYouMessage("teste")) || !strings.Contains(last.Body, ReasonTag("teste")) || strings.Contains(last.Body, "reason:erro") {
		t.Fatalf("last comment %+v", last)
	}

	b.comments = append(b.comments, board.Comment{Stage: board.UserStage, Body: "testei no aparelho, ok"})
	runner, stages, _ := newRunner(t, b)
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if len(*stages) != 0 || b.column != "Approved" || strings.Join(b.labels, ",") != "factory:shop" {
		t.Fatalf("stages %v column %s labels %v", *stages, b.column, b.labels)
	}
}

func TestAResultWithoutItsCommentIsAnError(t *testing.T) {
	b := &fakeBoard{}
	runner, _, _ := newRunner(t, b)
	runner.Executor = ExecutorFunc(func(AgentRun) (AgentResult, error) { return AgentResult{Text: "RESULT: spec"}, nil })
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	last := b.comments[len(b.comments)-1]
	if last.Stage != "needs-you" || !strings.Contains(last.Body, "não publicou o comentário `spec`") {
		t.Fatalf("last comment %+v", last)
	}
}

func TestWaitingAndDryRunTouchNothing(t *testing.T) {
	b := &fakeBoard{comments: comments("spec", "needs-you")}
	runner, stages, _ := newRunner(t, b)
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	b.comments = comments("spec")
	out := &bytes.Buffer{}
	runner.Out = out
	if err := runner.Run(card(t, runner.Config), Options{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if len(*stages) != 0 || len(b.moves) != 0 || runner.Sandbox.(*fakeSandbox).up != 0 {
		t.Fatalf("stages %v moves %v", *stages, b.moves)
	}
	if !strings.Contains(out.String(), "run factory:developer") || !strings.Contains(out.String(), "`implementation`") {
		t.Fatalf("dry run output:\n%s", out.String())
	}
}

func TestDryRunShowsTheCodexPrompt(t *testing.T) {
	b := &fakeBoard{comments: comments("spec")}
	runner, stages, _ := newRunner(t, b)
	runner.Config.Executor.Provider = config.ProviderCodex
	runner.Skills = func(string) ([]skills.Skill, error) {
		return []skills.Skill{{Name: "security", Description: "Security checklist.", Dir: "/skills/security"}}, nil
	}
	out := &bytes.Buffer{}
	runner.Out = out
	if err := runner.Run(card(t, runner.Config), Options{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if len(*stages) != 0 || len(b.moves) != 0 {
		t.Fatalf("stages %v moves %v", *stages, b.moves)
	}
	for _, want := range []string{"run developer with codex exec", "# Your role\n\nYou are the developer", "/skills/security/SKILL.md", "# Card"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the dry run lacks %q:\n%s", want, out.String())
		}
	}
}

func TestPullRequestBodyClosesTheCard(t *testing.T) {
	cfg := loadConfig(t)
	c := card(t, cfg)
	body := PullRequestBody(c, cfg.Repo("agent"), comments("spec", "implementation", "review:rejected", "implementation", "test:approved"))
	if !strings.HasPrefix(body, "Closes acme/shop#29\n") || !strings.Contains(body, "`implementation`: https://github.com/c/3") {
		t.Fatalf("body:\n%s", body)
	}
	if !strings.HasPrefix(PullRequestBody(c, c.Repo, nil), "Closes #29\n") {
		t.Fatal("same repository should close with #29")
	}
}

// TestClaudeAgentWritesTheSessionsPlugin runs the executor with a fake
// claude that records the plugin it was given.
func TestClaudeAgentWritesTheSessionsPlugin(t *testing.T) {
	cfg := loadConfig(t)
	dir := t.TempDir()
	definition := filepath.Join(dir, "definition")
	os.MkdirAll(filepath.Join(definition, "agents"), 0o755)
	os.WriteFile(filepath.Join(definition, "agents", "analyst.md"), []byte("---\nname: analyst\n---\nOur analyst.\n"), 0o644)
	cfg.Root = definition
	cfg.Agents = map[string]config.AgentSettings{"reviewer": {Model: "sonnet"}}
	skill := filepath.Join(dir, "security")
	os.MkdirAll(skill, 0o755)
	os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: security\n---\nChecklist.\n"), 0o644)

	record := filepath.Join(dir, "record")
	fake := filepath.Join(dir, "claude")
	os.WriteFile(fake, []byte(`#!/bin/sh
while [ $# -gt 0 ]; do
  if [ "$1" = "--plugin-dir" ]; then plugin="$2"; fi
  shift
done
{ ls "$plugin/agents"; ls "$plugin/skills" 2>/dev/null; cat "$plugin"/agents/*.md; grep -o '"name": "[a-z]*"' "$plugin/.claude-plugin/plugin.json"; } > `+record+`
echo '{"result": "done\nRESULT: review:approved", "total_cost_usd": 0.25}'
`), 0o755)
	cfg.Claude.Command = fake
	cfg.Claude.Args = nil
	worktree := t.TempDir()
	run := func(stage string, available []skills.Skill) string {
		t.Helper()
		result, err := ClaudeAgent(cfg, filepath.Join(dir, "logs")).Run(AgentRun{
			Card: card(t, cfg), Stage: *cfg.Stage(stage), Prompt: "p", Worktree: worktree,
			Worktrees: map[string]string{"shop": worktree}, Skills: available,
		})
		if err != nil {
			t.Fatal(err)
		}
		if outcome, _ := ParseResult(result.Text); outcome != "review:approved" || result.Cost != 0.25 {
			t.Fatalf("result %+v", result)
		}
		got, _ := os.ReadFile(record)
		return string(got)
	}

	review := run("review", []skills.Skill{{Name: "security", Dir: skill}})
	for _, want := range []string{"reviewer.md\nsecurity\n", "tools: Read, Grep, Glob, Bash, Skill", "model: sonnet", `"name": "factory"`} {
		if !strings.Contains(review, want) {
			t.Fatalf("the reviewer's plugin lacks %q:\n%s", want, review)
		}
	}
	if strings.Contains(review, "analyst.md") || strings.Contains(review, "tester.md") {
		t.Fatalf("the session got other agents:\n%s", review)
	}

	spec := run("spec", nil)
	if !strings.HasPrefix(spec, "analyst.md\n---\nname: analyst") || !strings.Contains(spec, "Our analyst.") || strings.Contains(spec, "security") {
		t.Fatalf("the analyst's plugin:\n%s", spec)
	}
}

func TestEachAgentGetsItsSkills(t *testing.T) {
	runner, _, _ := newRunner(t, &fakeBoard{}, "spec", "implementation", "review:approved", "test:approved")
	runner.Skills = func(agent string) ([]skills.Skill, error) {
		if agent == "reviewer" {
			return []skills.Skill{{Name: "security", Description: "Security checklist."}}, nil
		}
		return nil, nil
	}
	got := map[string]string{}
	inner := runner.Executor
	runner.Executor = ExecutorFunc(func(run AgentRun) (AgentResult, error) {
		var names []string
		for _, skill := range run.Skills {
			names = append(names, skill.Name)
		}
		got[run.Stage.Agent] = strings.Join(names, ",")
		if run.Stage.Agent == "reviewer" && !strings.Contains(run.Prompt, "- `factory:security`: Security checklist.") {
			t.Errorf("the reviewer's prompt does not list its skill:\n%s", run.Prompt)
		}
		if run.Stage.Agent == "developer" && strings.Contains(run.Prompt, "# Skills of this factory") {
			t.Error("the developer's prompt lists skills it does not have")
		}
		return inner.Run(run)
	})
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if got["reviewer"] != "security" || got["developer"] != "" || got["analyst"] != "" {
		t.Fatalf("skills %v", got)
	}

	b := &fakeBoard{}
	runner, stages, _ := newRunner(t, b)
	runner.Skills = func(string) ([]skills.Skill, error) { return nil, fmt.Errorf("git clone: network down") }
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if last := b.comments[len(b.comments)-1]; len(*stages) != 0 || last.Stage != "needs-you" || !strings.Contains(last.Body, "network down") {
		t.Fatalf("stages %v last %+v", *stages, last)
	}
}

// tracked records what a runner told its Track, "end" for the end.
func tracked(runner *Runner) *[]string {
	var calls []string
	runner.Track = func(_ config.Card, stage *config.Stage) {
		if stage == nil {
			calls = append(calls, "end")
			return
		}
		calls = append(calls, stage.Name+"/"+stage.Agent)
	}
	return &calls
}

func TestTrackHearsEveryStageAndTheEnd(t *testing.T) {
	runner, _, _ := newRunner(t, &fakeBoard{}, "spec", "implementation", "review:approved", "test:approved")
	calls := tracked(runner)
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, " "); got != "spec/analyst implementation/developer review/reviewer test/tester end" {
		t.Fatalf("got %s", got)
	}
}

func TestTrackHearsTheEndOnNeedsYouAndErrors(t *testing.T) {
	runner, _, _ := newRunner(t, &fakeBoard{}, "needs-you decisão")
	calls := tracked(runner)
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, " "); got != "spec/analyst end" {
		t.Fatalf("needs you: got %s", got)
	}

	runner, _, _ = newRunner(t, &fakeBoard{})
	runner.Executor = ExecutorFunc(func(AgentRun) (AgentResult, error) { return AgentResult{}, fmt.Errorf("boom") })
	calls = tracked(runner)
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, " "); got != "spec/analyst end" {
		t.Fatalf("error: got %s", got)
	}

	runner, _, _ = newRunner(t, &fakeBoard{})
	calls = tracked(runner)
	if err := runner.Run(card(t, runner.Config), Options{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a dry run was tracked: %v", *calls)
	}
}
