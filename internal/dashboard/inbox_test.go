package dashboard

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/watch"
)

// withGate gives the spec stage a gate and puts shop-50 waiting at it.
func withGate(t *testing.T, server *Server, b *fakeBoard) {
	t.Helper()
	cfg := server.Factories[0].Config
	cfg.Pipeline.Stages[0].Gates = map[string]config.Gate{"spec": {Ask: "A especificação está boa?"}}
	b.items = append(b.items, board.Item{Repo: "acme/shop", Number: 50, Title: "Com gate", Column: "Needs You"})
	b.comments[50] = []board.Comment{comment("spec", "## Especificação"),
		{Stage: "gate:spec", Body: "## Aprovação: spec\n\nA especificação está boa?", CreatedAt: "2026-12-02T09:00:00Z", URL: "https://github.com/acme/shop/issues/50#c2"}}
}

func TestTheInboxListsGatesNeedsYouAndMerges(t *testing.T) {
	server, b, _, _, _ := newServer(t)
	withGate(t, server, b)
	var inbox struct {
		Items  []InboxItem `json:"items"`
		Errors []string    `json:"errors"`
	}
	get(t, server, "/api/inbox", &inbox)
	var got []string
	for _, item := range inbox.Items {
		got = append(got, item.Kind+" "+item.Card.Ref)
	}
	if strings.Join(got, ", ") != "gate shop-50, needs-you shop-30, merge agent-4" {
		t.Fatalf("inbox %v", got)
	}
	gate := inbox.Items[0].Card.NeedsYou
	if gate.Gate != "spec" || !gate.Waiting || gate.Reason != "aprovação" || !strings.Contains(gate.Question, "A especificação está boa?") || gate.URL == "" {
		t.Fatalf("gate %+v", gate)
	}
	needsYou := inbox.Items[1].Card.NeedsYou
	if needsYou.Gate != "" || needsYou.Reason != "decisão" || !strings.HasSuffix(needsYou.Question, "Mais uma") {
		t.Fatalf("needs you %+v", needsYou)
	}
	if len(inbox.Items[2].Card.PullRequests) != 2 || inbox.Items[0].Factory != "shop" {
		t.Fatalf("merge %+v", inbox.Items[2])
	}
}

func TestAnswerPostsTheUsersCommentAndResumes(t *testing.T) {
	server, b, _, launcher, _ := newServer(t)
	if recorder := post(server, "/api/cards/30/answer", `{"text": "  "}`, ""); recorder.Code != 400 || !strings.Contains(recorder.Body.String(), "write the answer") {
		t.Fatalf("empty answer: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := post(server, "/api/cards/44/answer", `{"text": "oi"}`, ""); recorder.Code != 409 {
		t.Fatalf("card not in Needs You: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := post(server, "/api/cards/30/answer", `{"text": "Use a 8080."}`, ""); recorder.Code != 202 {
		t.Fatalf("answer: %d %s", recorder.Code, recorder.Body)
	}
	if strings.Join(b.posted, "|") != "30 user: Use a 8080." || len(launcher.launched) != 1 || strings.Join(launcher.launched[0], " ") != "run shop-30" {
		t.Fatalf("posted %v launched %v", b.posted, launcher.launched)
	}
	// Answered on the issue already: resuming needs no text.
	if recorder := post(server, "/api/cards/30/answer", `{}`, ""); recorder.Code != 202 || len(b.posted) != 1 {
		t.Fatalf("resume: %d %s %v", recorder.Code, recorder.Body, b.posted)
	}
	launcher.busy = true
	if recorder := post(server, "/api/cards/30/answer", `{"text": "de novo"}`, ""); recorder.Code != 409 || len(b.posted) != 1 {
		t.Fatalf("busy card: %d %v", recorder.Code, b.posted)
	}
}

func TestGatesAreApprovedOrSentBackFromTheDashboard(t *testing.T) {
	server, b, _, launcher, _ := newServer(t)
	withGate(t, server, b)
	if recorder := post(server, "/api/cards/50/gate", `{"answer": "changes"}`, ""); recorder.Code != 400 {
		t.Fatalf("changes without text: %d", recorder.Code)
	}
	if recorder := post(server, "/api/cards/50/gate", `{"answer": "maybe"}`, ""); recorder.Code != 400 {
		t.Fatalf("unknown answer: %d", recorder.Code)
	}
	if recorder := post(server, "/api/cards/30/gate", `{"answer": "approved"}`, ""); recorder.Code != 409 {
		t.Fatalf("card at no gate: %d", recorder.Code)
	}
	if recorder := post(server, "/api/cards/50/gate", `{"answer": "approved"}`, ""); recorder.Code != 202 {
		t.Fatalf("approve: %d %s", recorder.Code, recorder.Body)
	}
	if strings.Join(b.posted, "|") != "50 gate:spec:approved: ## Aprovado no painel" || strings.Join(launcher.launched[0], " ") != "run shop-50" {
		t.Fatalf("posted %v launched %v", b.posted, launcher.launched)
	}
	// The card left the gate: a second answer is refused.
	if recorder := post(server, "/api/cards/50/gate", `{"answer": "approved"}`, ""); recorder.Code != 409 {
		t.Fatalf("answered gate: %d", recorder.Code)
	}

	b.comments[50] = append(b.comments[50], comment("gate:spec", "## Aprovação: spec"))
	if recorder := post(server, "/api/cards/50/gate", `{"answer": "changes", "text": "Falta o caso de erro."}`, ""); recorder.Code != 202 {
		t.Fatalf("changes: %d %s", recorder.Code, recorder.Body)
	}
	if b.posted[1] != "50 gate:spec:changes: ## Mudanças pedidas no painel\n\nFalta o caso de erro." {
		t.Fatalf("posted %q", b.posted[1])
	}
	for _, marker := range []string{"gate:spec:approved", "gate:spec:changes"} {
		if !strings.Contains(strings.Join(server.Factories[0].Config.Markers(), " "), marker) {
			t.Fatalf("%s is not a marker of the pipeline", marker)
		}
	}
}

func TestNewCardOpensAnIssueAndCanStartIt(t *testing.T) {
	server, b, _, launcher, _ := newServer(t)
	if recorder := post(server, "/api/issues", `{"title": " "}`, ""); recorder.Code != 400 || len(b.created) != 0 {
		t.Fatalf("no title: %d %v", recorder.Code, b.created)
	}
	if recorder := post(server, "/api/issues", `{"title": "X", "column": "nope"}`, ""); recorder.Code != 400 || len(b.created) != 0 {
		t.Fatalf("unknown column: %d %v", recorder.Code, b.created)
	}
	var created map[string]string
	recorder := post(server, "/api/issues", `{"title": "Exportar G-code", "body": "Corpo", "parent": "44", "labels": ["factory:go"], "run": true}`, "")
	if recorder.Code != 201 {
		t.Fatalf("new card: %d %s", recorder.Code, recorder.Body)
	}
	if err := jsonUnmarshal(recorder.Body.Bytes(), &created); err != nil || created["card"] != "shop-99" || created["id"] != "1" {
		t.Fatalf("created %v %v", created, err)
	}
	if strings.Join(b.created, "|") != `shop "Exportar G-code" "Corpo" [factory:go]|sub-issue of shop-44: 999` ||
		strings.Join(b.moved, "|") != "shop-99 → todo" || strings.Join(launcher.launched[0], " ") != "run shop-99" {
		t.Fatalf("created %v moved %v launched %v", b.created, b.moved, launcher.launched)
	}
}

func TestOverviewSumsUpEachFactory(t *testing.T) {
	server, b, _, _, clock := newServer(t)
	withGate(t, server, b)
	server.Factories = append(server.Factories, &Factory{Name: "broken", Error: "schemaVersion is missing"})
	cfg := server.Factories[0].Config
	logs := filepath.Join(cfg.Sandbox.Dir, "logs")
	os.MkdirAll(logs, 0o755)
	recent := clock.Add(-24 * time.Hour).Local().Format(logTime)
	old := clock.Add(-8 * 24 * time.Hour).Local().Format(logTime)
	os.WriteFile(filepath.Join(logs, "shop-44-spec-"+recent+".json"), []byte(`{"total_cost_usd": 1.25}`), 0o644)
	os.WriteFile(filepath.Join(logs, "shop-44-spec-"+old+".json"), []byte(`{"total_cost_usd": 9}`), 0o644)
	watch.WriteQueue(cfg, *clock, []watch.Action{{Card: "shop-10", Automation: "comecar", Why: "every slot of shop is taken"}})

	var list []Overview
	get(t, server, "/api/overview", &list)
	if len(list) != 2 || list[1].Error == "" {
		t.Fatalf("overview %+v", list)
	}
	o := list[0]
	if o.SlotsUsed != 1 || o.SlotsTotal != 2 || o.NeedsYou != 1 || o.Gates != 1 || o.Approved != 1 || o.Cost7Days != 1.25 ||
		len(o.Queue) != 1 || o.Queue[0].Card != "shop-10" || len(o.Repos) != 2 || len(o.Problems) != 0 {
		t.Fatalf("shop %+v", o)
	}
	// An old queue means the watch stopped: it is not shown.
	*clock = clock.Add(QueueFresh + time.Minute)
	get(t, server, "/api/overview", &list)
	if list[0].Queue != nil {
		t.Fatalf("stale queue %+v", list[0].Queue)
	}
}

func TestThePipelineGraphAndTheDefinition(t *testing.T) {
	server, b, _, _, _ := newServer(t)
	withGate(t, server, b)
	var graph Graph
	get(t, server, "/api/pipeline", &graph)
	cfg := server.Factories[0].Config
	if len(graph.Stages) != len(cfg.Pipeline.Stages) || graph.Stages[0].Name != "spec" || graph.Stages[0].Column != "Refinement" ||
		len(graph.Stages[0].Gates) != 1 || graph.Stages[0].Gates[0].Changes != "spec" || graph.Approved != "Approved" || graph.NeedsYou != "Needs You" || len(graph.Start) == 0 {
		t.Fatalf("graph %+v", graph)
	}
	var limited bool
	for _, stage := range graph.Stages {
		for _, edge := range stage.Edges {
			if strings.HasSuffix(edge.Result, ":rejected") && edge.Limit == cfg.Pipeline.MaxRejections {
				limited = true
			}
		}
	}
	if !limited {
		t.Fatalf("no rejection carries maxRejections: %+v", graph.Stages)
	}

	var definition Definition
	get(t, server, "/api/definition", &definition)
	if len(definition.Files) < 2 || definition.Files[0].Path != "factory.yaml" || !strings.Contains(definition.Files[0].Content, "name: shop") ||
		definition.Files[1].Path != "skills/refs.yaml" || !strings.Contains(definition.Pipeline, "gate spec") {
		t.Fatalf("definition files %+v", definition.Files)
	}
	var analyst *Agent
	for i := range definition.Agents {
		if len(definition.Agents[i].Stages) > 0 && definition.Agents[i].Stages[0] == "spec" {
			analyst = &definition.Agents[i]
		}
	}
	if analyst == nil || analyst.Source != "default" {
		t.Fatalf("agents %+v", definition.Agents)
	}

	server.Factories = append(server.Factories, &Factory{Name: "broken", Error: "schemaVersion is missing"})
	get(t, server, "/api/definition?factory=broken", &definition)
	if definition.Error != "schemaVersion is missing" || len(definition.Files) != 0 {
		t.Fatalf("broken %+v", definition)
	}
}

func TestMetricsMeasureTheFinishedCards(t *testing.T) {
	server, b, _, _, clock := newServer(t)
	at := func(hour int) string { return time.Date(2026, 12, 1, hour, 0, 0, 0, time.UTC).Format(time.RFC3339) }
	b.items[4].ClosedAt = at(20) // shop-12, Done
	b.items[5].ClosedAt = at(21) // shop-17, Done without the factory
	b.comments[12] = []board.Comment{
		{Stage: "spec", CreatedAt: at(8)},
		{Stage: "review:rejected", CreatedAt: at(9)},
		{Stage: "needs-you", Body: "## Precisa de você\n\nfalhou\n\n<!-- reason:erro -->", CreatedAt: at(10)},
		{Stage: board.UserStage, CreatedAt: at(11)},
		{Stage: "needs-you", Body: "teste manual\n\n<!-- reason:teste -->", CreatedAt: at(12)},
		{Stage: "approved", CreatedAt: at(14)},
	}
	b.comments[4] = []board.Comment{{Stage: "spec", CreatedAt: at(9)}, {Stage: "approved", Body: "## Aprovado", CreatedAt: at(10)}}
	// Approved by hand, without any stage of the factory: not measured.
	b.items = append(b.items, board.Item{Repo: "acme/shop", Number: 60, Title: "À mão", Column: "Done", ClosedAt: at(22)})
	b.comments[60] = []board.Comment{{Stage: "approved", CreatedAt: at(21)}}
	logs := filepath.Join(server.Factories[0].Config.Sandbox.Dir, "logs")
	os.MkdirAll(logs, 0o755)
	os.WriteFile(filepath.Join(logs, "shop-12-spec-20261201-080000.json"), []byte(`{"duration_ms": 60000, "total_cost_usd": 2}`), 0o644)
	os.WriteFile(filepath.Join(logs, "shop-12-implementation-20261201-090000.json"), []byte(`{"duration_ms": 120000, "total_cost_usd": 4}`), 0o644)
	os.WriteFile(filepath.Join(logs, "agent-4-spec-20261201-090000.json"), []byte(`{"duration_ms": 20000, "total_cost_usd": 1}`), 0o644)

	var m Metrics
	get(t, server, "/api/metrics", &m)
	if m.Error != "" || m.Approved != 2 || m.Autonomous != 1 || m.Autonomy == nil || *m.Autonomy != 0.5 || m.CostPerCard != 3.5 || m.RejectionsPerCard != 0.5 {
		t.Fatalf("metrics %+v", m)
	}
	// From the first comment to the approval: 6h and 1h; from the approval to the merge: 6h.
	if m.ToApprovedMs != (7*time.Hour/2).Milliseconds() || m.ToMergeMs != (6*time.Hour).Milliseconds() {
		t.Fatalf("cycle %d %d", m.ToApprovedMs, m.ToMergeMs)
	}
	if len(m.Stages) != 2 || m.Stages[0].Stage != "spec" || m.Stages[0].Sessions != 2 || m.Stages[0].AvgDurationMs != 40000 || m.Stages[1].AvgCostUsd != 4 {
		t.Fatalf("stages %+v", m.Stages)
	}
	if m.Cards[0].Ref != "shop-12" || m.Cards[0].Interventions != 1 || m.Cards[0].MergedAt != at(20) || m.Cards[1].MergedAt != "" {
		t.Fatalf("cards %+v", m.Cards)
	}

	// Within the cache nothing is read; after it, only the open card's comments.
	reads := b.commentReads
	get(t, server, "/api/metrics", &m)
	if b.commentReads != reads {
		t.Fatalf("read comments within the cache")
	}
	*clock = clock.Add(MetricsCache)
	get(t, server, "/api/metrics", &m)
	if b.commentReads != reads+1 {
		t.Fatalf("read %d comments after the cache, want only agent-4's", b.commentReads-reads)
	}
}

func TestEventsTellThePageWhatChanged(t *testing.T) {
	server, _, sandboxes, _, _ := newServer(t)
	defer func(every time.Duration) { EventsEvery = every }(EventsEvery)
	EventsEvery = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/api/events", nil).WithContext(ctx)
	request.Host = "127.0.0.1:7400"
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	handler := server.Handler()
	go func() {
		handler.ServeHTTP(recorder, request)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	sandboxes.mu.Lock()
	sandboxes.slots = nil // the slot of shop-17 went down
	sandboxes.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	body := recorder.Body.String()
	if recorder.Header().Get("Content-Type") != "text/event-stream" || strings.Count(body, "event: change") != 2 {
		t.Fatalf("events %s\n%q", recorder.Header(), body)
	}
}
