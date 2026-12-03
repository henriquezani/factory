package pipeline

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
)

// withPlanReview gives the spec stage a gate, as a factory would declare it.
func withPlanReview(cfg *config.Config, gate config.Gate) {
	if gate.Ask == "" {
		gate.Ask = "Aprove a especificação ou diga o que mudar."
	}
	cfg.Stage("spec").Gates = map[string]config.Gate{"plan-review": gate}
	cfg.Pipeline.NeedsYou.Labels[ReasonApproval] = "precisa: aprovação"
}

func user(body string) board.Comment { return board.Comment{Stage: board.UserStage, Body: body} }

func TestDecideAtAGate(t *testing.T) {
	cfg := loadConfig(t)
	withPlanReview(cfg, config.Gate{})
	at := comments("spec", "gate:plan-review")
	cases := []struct {
		name    string
		list    []board.Comment
		next    string
		waiting bool
	}{
		{"no answer", at, "", true},
		{"a plain reply", append(at, user("vou ler amanhã")), "", true},
		{"approved", append(at, user("/aprovar")), "implementation", false},
		{"approved with text", append(at, user("  /Aprovar, ficou bom")), "implementation", false},
		{"changes", append(at, user("/mudar use a fila existente")), "spec", false},
		{"the last command wins", append(at, user("/mudar x"), user("/aprovar")), "implementation", false},
		{"approved elsewhere", comments("spec", "gate:plan-review", "gate:plan-review:approved"), "implementation", false},
		{"changes elsewhere", comments("spec", "gate:plan-review", "gate:plan-review:changes"), "spec", false},
	}
	for _, c := range cases {
		decision, err := Decide(cfg, c.list, "spec")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if decision.Next != c.next || decision.Waiting != c.waiting {
			t.Errorf("%s: got %+v", c.name, decision)
		}
	}

	withPlanReview(cfg, config.Gate{Approved: "review", Changes: "implementation"})
	decision, _ := Decide(cfg, append(at, user("/aprovar")), "spec")
	other, _ := Decide(cfg, append(at, user("/mudar")), "spec")
	if decision.Next != "review" || other.Next != "implementation" {
		t.Fatalf("declared targets: %s %s", decision.Next, other.Next)
	}

	cfg.Stage("spec").Gates = nil
	if _, err := Decide(cfg, at, "spec"); err == nil || !strings.Contains(err.Error(), "no longer has") {
		t.Fatalf("a gate the pipeline lost: %v", err)
	}
}

func TestAGateStopsTheRunUntilApproved(t *testing.T) {
	b := &fakeBoard{}
	runner, stages, notified := newRunner(t, b, "spec")
	withPlanReview(runner.Config, config.Gate{})
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	last := b.comments[len(b.comments)-1]
	if strings.Join(*stages, ",") != "spec" || last.Stage != "gate:plan-review" || !strings.Contains(last.Body, "Aprove a especificação") ||
		!strings.Contains(last.Body, "seguir para **implementation**") || !strings.Contains(last.Body, "voltar para **spec**") {
		t.Fatalf("stages %v last %+v", *stages, last)
	}
	if b.column != "needs-you" || !slices.Contains(b.labels, "precisa: aprovação") || len(*notified) != 1 {
		t.Fatalf("column %s labels %v notified %v", b.column, b.labels, *notified)
	}

	// Still waiting: nothing runs.
	runner, stages, _ = newRunner(t, b)
	withPlanReview(runner.Config, config.Gate{})
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil || len(*stages) != 0 {
		t.Fatalf("ran while waiting: %v %v", *stages, err)
	}

	b.comments = append(b.comments, user("/aprovar"))
	runner, stages, _ = newRunner(t, b, "implementation", "review:approved", "test:approved")
	withPlanReview(runner.Config, config.Gate{})
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*stages, ",") != "implementation,review,test" || b.column != "Approved" || strings.Join(b.labels, ",") != "factory:shop" {
		t.Fatalf("after approval: stages %v column %s labels %v", *stages, b.column, b.labels)
	}
}

func TestStartRulesPickTheEntry(t *testing.T) {
	b := &fakeBoard{labels: []string{"tipo: docs"}}
	runner, stages, _ := newRunner(t, b, "implementation", "review:approved", "test:approved")
	runner.Config.Pipeline.Start = config.Start{
		{When: &config.Condition{Labels: []string{"tipo: docs"}}, To: "implementation"},
		{When: &config.Condition{Labels: []string{"pronto"}}, To: "spec"},
	}
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if (*stages)[0] != "implementation" {
		t.Fatalf("stages %v", *stages)
	}

	b = &fakeBoard{labels: []string{"outro"}}
	runner, stages, _ = newRunner(t, b)
	runner.Config.Pipeline.Start = config.Start{{When: &config.Condition{Labels: []string{"pronto"}}, To: "spec"}}
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	last := b.comments[len(b.comments)-1]
	if len(*stages) != 0 || b.column != "needs-you" || !strings.Contains(last.Body, "Nenhuma regra de entrada") || !strings.Contains(last.Body, "outro") {
		t.Fatalf("no rule: stages %v column %s last %+v", *stages, b.column, last)
	}
}

func TestAChangedPipelineNeedsConsent(t *testing.T) {
	b := &fakeBoard{comments: []board.Comment{
		{Stage: config.PipelineMarker, Body: "## Esteira\n\n<!-- pipeline:0123456789ab -->\n"},
		{Stage: "spec"},
	}}
	runner, stages, _ := newRunner(t, b, "implementation", "review:approved", "test:approved")
	err := runner.Run(card(t, runner.Config), Options{})
	if err == nil || !strings.Contains(err.Error(), "0123456789ab") || !strings.Contains(err.Error(), "--accept-new-pipeline") || len(*stages) != 0 {
		t.Fatalf("expected a refusal, got %v (stages %v)", err, *stages)
	}

	out := &bytes.Buffer{}
	runner.Out = out
	if err := runner.Run(card(t, runner.Config), Options{DryRun: true}); err != nil || !strings.Contains(out.String(), "warning: the pipeline changed") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}

	if err := runner.Run(card(t, runner.Config), Options{AcceptNewPipeline: true}); err != nil {
		t.Fatal(err)
	}
	recorded := 0
	for _, comment := range b.comments {
		if comment.Stage == config.PipelineMarker && strings.Contains(comment.Body, runner.Config.Pipeline.Hash()) {
			recorded++
		}
	}
	if recorded != 1 || b.column != "Approved" {
		t.Fatalf("recorded %d, column %s", recorded, b.column)
	}

	// The next run of the same card follows the recorded pipeline quietly.
	before := len(b.comments)
	b.comments = append(b.comments[:len(b.comments)-1:len(b.comments)-1], board.Comment{Stage: "test:rejected"})
	runner, _, _ = newRunner(t, b, "implementation", "review:approved", "test:approved")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	for _, comment := range b.comments[before-1:] {
		if comment.Stage == config.PipelineMarker {
			t.Fatal("posted the pipeline again")
		}
	}
}

func TestTheFirstRunRecordsThePipeline(t *testing.T) {
	b := &fakeBoard{}
	runner, _, _ := newRunner(t, b, "spec", "implementation", "review:approved", "test:approved")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	first := b.comments[0]
	if first.Stage != config.PipelineMarker || !strings.Contains(first.Body, "spec → implementation → review → test") ||
		pipelineHash(first.Body) != runner.Config.Pipeline.Hash() {
		t.Fatalf("first comment %+v", first)
	}
}

func TestOutputsGoIntoThePrompt(t *testing.T) {
	cfg := loadConfig(t)
	stage := *cfg.Stage("spec")
	stage.Outputs = "Os casos de teste numerados."
	prompt := Prompt(cfg, card(t, cfg), board.Issue{Title: "t"}, stage, map[string]string{"shop": "/w"}, nil, nil)
	if !strings.Contains(prompt, "# What your comment must contain") || !strings.Contains(prompt, "Os casos de teste numerados.") {
		t.Fatalf("prompt:\n%s", prompt)
	}
	if strings.Contains(Prompt(cfg, card(t, cfg), board.Issue{}, *cfg.Stage("review"), nil, nil, nil), "must contain") {
		t.Fatal("a stage without outputs got the section")
	}
}
