package config

import (
	"maps"
	"strings"
	"testing"
)

func names(p Pipeline) string {
	var list []string
	for _, stage := range p.Stages {
		list = append(list, stage.Name+":"+stage.Agent)
	}
	return strings.Join(list, " ")
}

func TestTheShopFactoryExtendsTheDefault(t *testing.T) {
	cfg := loadFactory(t)
	p := cfg.Pipeline
	if p.Extends != "default" || names(p) != "spec:analyst implementation:developer review:reviewer test:tester" || p.MaxRejections != 3 {
		t.Fatalf("pipeline %s %s %d", p.Extends, names(p), p.MaxRejections)
	}
	if !strings.Contains(cfg.Stage("spec").Instructions, "TestDataSeeder") || cfg.Stage("spec").Column != "refinement" {
		t.Fatal("the spec stage lost its instructions or its column")
	}
	test := cfg.Stage("test").Next
	if len(test) != 3 || test["test:approved hardware"].To != "needs-you:teste" || test["test:rejected"].To != "implementation" {
		t.Fatalf("test.next %v", test)
	}
	if len(p.NeedsYou.Labels) != 3 || p.NeedsYou.Column != "needs-you" || p.Approved.Marker != "approved" {
		t.Fatalf("ends %+v %+v", p.NeedsYou, p.Approved)
	}
	if p.Entry("shop", nil) != "spec" {
		t.Fatal("cards must enter at spec")
	}
}

// extended loads minimal with its pipeline replaced.
func extended(t *testing.T, pipeline string) (*Config, error) {
	t.Helper()
	head, _, _ := strings.Cut(minimal, "pipeline:")
	board := strings.Replace(head, "columns: [{key: x, name: X}]", "columns: [{key: refinement, name: R}, {key: in-progress, name: P}, {key: code-review, name: C}, {key: testing, name: T}, {key: needs-you, name: N}, {key: approved, name: A}]", 1)
	return Load(writeFactory(t, board+"pipeline:\n"+pipeline))
}

func TestExtendMergesByName(t *testing.T) {
	cfg, err := extended(t, `
  extends: default
  maxRejections: 2
  start:
    - when: {labels: [docs]}
      to: implementation
    - to: spec
  stages:
    - name: review
      remove: true
    - name: implementation
      next: {implementation: security}
    - name: security
      agent: reviewer
      column: code-review
      outputs: The findings.
      next:
        "security:approved": test
        "security:rejected": {to: implementation, limit: 4}
    - name: test
      next: {"test:rejected": null, "test:failed": implementation}
    - name: spec
      gates:
        plan-review: {ask: "Approve the plan?"}
  needsYou:
    labels: {aprovação: "needs: approval"}
`)
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Pipeline
	if names(p) != "spec:analyst implementation:developer test:tester security:reviewer" || p.MaxRejections != 2 {
		t.Fatalf("stages %s max %d", names(p), p.MaxRejections)
	}
	if cfg.Stage("implementation").Next["implementation"].To != "security" || cfg.Stage("implementation").Column != "in-progress" {
		t.Fatalf("implementation %+v", cfg.Stage("implementation"))
	}
	security := cfg.Stage("security")
	if security.Next["security:rejected"] != (Target{To: "implementation", Limit: 4}) || security.Outputs != "The findings." {
		t.Fatalf("security %+v", security)
	}
	test := cfg.Stage("test").Next
	if _, ok := test["test:rejected"]; ok || test["test:failed"].To != "implementation" || test["test:approved"].To != "approved" {
		t.Fatalf("test.next %v", test)
	}
	if gate := cfg.Stage("spec").Gates["plan-review"]; gate.Ask != "Approve the plan?" {
		t.Fatalf("gates %v", cfg.Stage("spec").Gates)
	}
	if p.Entry("a", []string{"docs"}) != "implementation" || p.Entry("a", nil) != "spec" {
		t.Fatal("start rules")
	}
	if p.Limit(security, "security:rejected") != 4 || p.Limit(cfg.Stage("implementation"), "implementation") != 0 {
		t.Fatal("limits")
	}
	if p.NeedsYou.Labels["aprovação"] != "needs: approval" {
		t.Fatalf("labels %v", p.NeedsYou.Labels)
	}
	describe := cfg.Describe()
	for _, want := range []string{"extends default", "labels docs → implementation", "any card → spec", "security:rejected → implementation (the 4th time: Needs You)", "gate plan-review: asks the user; /aprovar → where the result goes, /mudar → spec"} {
		if !strings.Contains(describe, want) {
			t.Errorf("describe lacks %q:\n%s", want, describe)
		}
	}
	markers := strings.Join(cfg.Markers(), " ")
	for _, want := range []string{"security:rejected", "gate:plan-review", "gate:plan-review:approved", "gate:plan-review:changes", "pipeline"} {
		if !strings.Contains(markers, want) {
			t.Errorf("markers lack %s: %s", want, markers)
		}
	}
}

func TestExtendErrors(t *testing.T) {
	cases := map[string]struct{ pipeline, want string }{
		"unknown blueprint":      {"  extends: fancy\n", `no built-in pipeline "fancy"`},
		"remove unknown":         {"  extends: default\n  stages: [{name: deploy, remove: true}]\n", "pipeline.deploy: remove, but default has no such stage"},
		"remove without base":    {"  stages: [{name: spec, agent: analyst, column: refinement, next: {spec: approved}, remove: true}]\n  approved: {column: approved}\n  needsYou: {column: needs-you}\n", "remove only works"},
		"gate without ask":       {"  extends: default\n  stages: [{name: spec, gates: {review: {approved: test}}}]\n", ""},
		"gate bad target":        {"  extends: default\n  stages: [{name: spec, gates: {review: {ask: \"ok?\", changes: nowhere}}}]\n", `gates.review: unknown target "nowhere"`},
		"gate bad name":          {"  extends: default\n  stages: [{name: spec, gates: {Review_1: {ask: \"ok?\"}}}]\n", "a gate's name"},
		"start unknown":          {"  extends: default\n  start: deploy\n", `pipeline.start[0]: unknown stage "deploy"`},
		"start bad repo":         {"  extends: default\n  start: [{when: {repo: other}, to: spec}]\n", `unknown repository "other"`},
		"negative limit":         {"  extends: default\n  stages: [{name: review, next: {\"review:rejected\": {to: implementation, limit: -1}}}]\n", "limit must be 1 or more"},
		"new stage without next": {"  extends: default\n  stages: [{name: deploy, agent: tester, column: testing}]\n", "pipeline.deploy: next is required"},
	}
	for name, c := range cases {
		_, err := extended(t, c.pipeline)
		if c.want == "" {
			// A gate without ask is a removal: nothing to remove is fine.
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: expected %q, got %v", name, c.want, err)
		}
	}
}

func TestTheDefaultPipelineRoutesHardwareTests(t *testing.T) {
	base, err := extended(t, "  extends: default\n")
	if err != nil {
		t.Fatal(err)
	}
	test := base.Stage("test").Next
	if len(test) != 3 || test["test:approved hardware"].To != "needs-you:teste" || test["test:approved"].To != "approved" || test["test:rejected"].To != "implementation" {
		t.Fatalf("test.next %v", test)
	}
	if describe := base.Describe(); !strings.Contains(describe, "test:approved hardware → needs-you:teste") {
		t.Errorf("describe lacks the hardware way:\n%s", describe)
	}

	// Declarar o mesmo alvo não muda nada, nem o hash.
	same, err := extended(t, "  extends: default\n  stages: [{name: test, next: {\"test:approved hardware\": \"needs-you:teste\"}}]\n")
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(same.Stage("test").Next, test) || same.Pipeline.Hash() != base.Pipeline.Hash() {
		t.Fatalf("same target: test.next %v hash %s, want %s", same.Stage("test").Next, same.Pipeline.Hash(), base.Pipeline.Hash())
	}

	// null tira o caminho e mantém os outros dois.
	dropped, err := extended(t, "  extends: default\n  stages: [{name: test, next: {\"test:approved hardware\": null}}]\n")
	if err != nil {
		t.Fatal(err)
	}
	next := dropped.Stage("test").Next
	if _, ok := next["test:approved hardware"]; ok || len(next) != 2 || next["test:approved"].To != "approved" || next["test:rejected"].To != "implementation" {
		t.Fatalf("dropped: test.next %v", next)
	}
}

func TestHashIgnoresProse(t *testing.T) {
	base, err := extended(t, "  extends: default\n")
	if err != nil {
		t.Fatal(err)
	}
	reworded, err := extended(t, "  extends: default\n  context: Other words.\n  stages: [{name: spec, instructions: Read the plan., outputs: A spec.}]\n")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := extended(t, "  extends: default\n  stages: [{name: spec, gates: {plan: {ask: \"ok?\"}}}]\n")
	if err != nil {
		t.Fatal(err)
	}
	if base.Pipeline.Hash() != reworded.Pipeline.Hash() {
		t.Fatal("rewording changed the hash")
	}
	if base.Pipeline.Hash() == changed.Pipeline.Hash() || len(base.Pipeline.Hash()) != 12 {
		t.Fatal("a new gate did not change the hash")
	}
}

func TestNoStartRuleMatches(t *testing.T) {
	cfg, err := extended(t, "  extends: default\n  start: [{when: {labels: [ready]}, to: spec}]\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Pipeline.Entry("a", []string{"other"}) != "" || cfg.Pipeline.Entry("a", []string{"ready", "other"}) != "spec" {
		t.Fatal("entry")
	}
	rule := StartRule{When: &Condition{NotLabels: []string{"wip"}, Repo: "a"}, To: "spec"}
	if !rule.Matches("a", nil) || rule.Matches("a", []string{"wip"}) || rule.Matches("b", nil) {
		t.Fatal("matches")
	}
}
