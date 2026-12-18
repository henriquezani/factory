package watch

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/launch"
	"github.com/henriquezani/factory/internal/pipeline"
	"github.com/henriquezani/factory/internal/runs"
	"github.com/henriquezani/factory/internal/sandbox"
)

type fakeBoard struct {
	items    []board.Item
	comments map[int][]board.Comment
	reads    int
}

func (b *fakeBoard) Cards() ([]board.Item, error) { b.reads++; return b.items, nil }
func (b *fakeBoard) Comments(card config.Card) ([]board.Comment, error) {
	return b.comments[card.Number], nil
}

type fakePRs map[int][]pipeline.PullRequest

func (p fakePRs) PullRequests(card config.Card) ([]pipeline.PullRequest, error) {
	return p[card.Number], nil
}

type fakeSlots map[int]sandbox.Slot

func (s fakeSlots) Slots() (map[int]sandbox.Slot, error) { return s, nil }

type fakeLauncher struct {
	started []string
	busy    map[string]bool
}

func (l *fakeLauncher) Launch(_ *config.Config, card, _ string, args []string) (launch.Job, error) {
	l.started = append(l.started, strings.Join(args, " "))
	if l.busy == nil {
		l.busy = map[string]bool{}
	}
	l.busy[card] = true
	return launch.Job{}, nil
}
func (l *fakeLauncher) Jobs() []launch.Job              { return nil }
func (l *fakeLauncher) Job(string) (launch.Job, bool)   { return launch.Job{}, false }
func (l *fakeLauncher) Busy(_ string, card string) bool { return l.busy[card] }

const repo = "acme/shop"

func item(number int, column string, labels ...string) board.Item {
	return board.Item{Repo: repo, Number: number, Column: column, State: "OPEN", Labels: labels}
}

// newWatcher is the Shop factory with three automations: start labeled
// cards in Todo, finish merged ones, and send back approved cards whose pull
// request asks for changes.
func newWatcher(t *testing.T, b *fakeBoard, prs fakePRs, slots fakeSlots) (*Watcher, *fakeLauncher, *config.Config) {
	t.Helper()
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sandbox.Dir = t.TempDir()
	cfg.Automations = []config.Automation{
		{Name: "start", When: config.Trigger{Label: "factory:go", Column: "todo"}, Do: config.Action{Kind: "run"}},
		{Name: "merged", When: config.Trigger{PullRequest: "merged"}, Do: config.Action{Kind: "done"}},
		{Name: "changes", When: config.Trigger{PullRequest: "changes"}, Do: config.Action{Kind: "run"}},
	}
	launcher := &fakeLauncher{}
	w := &Watcher{
		Load: func() ([]*Factory, error) {
			return []*Factory{{Config: cfg, Board: b, PRs: prs, Sandboxes: slots}}, nil
		},
		Launcher: launcher,
		Now:      func() time.Time { return time.Date(2026, 12, 2, 15, 0, 0, 0, time.Local) },
		Out:      &bytes.Buffer{},
	}
	return w, launcher, cfg
}

func started(actions []Action) string {
	var list []string
	for _, a := range actions {
		if a.Started {
			list = append(list, a.Automation+":"+strings.Join(a.Args, " "))
		}
	}
	return strings.Join(list, ", ")
}

func TestALabeledCardInTodoStartsOnce(t *testing.T) {
	closed := item(13, "Todo", "factory:go")
	closed.State = "CLOSED"
	b := &fakeBoard{items: []board.Item{
		item(10, "Todo", "factory:go"), item(11, "Todo"), item(12, "Refinement", "factory:go"), closed,
		{Repo: "someone/else", Number: 5, Column: "Todo", State: "OPEN", Labels: []string{"factory:go"}},
	}}
	w, launcher, _ := newWatcher(t, b, fakePRs{}, fakeSlots{})
	if got := started(w.Tick()); got != "start:run shop-10" {
		t.Fatalf("first tick: %s", got)
	}
	if got := started(w.Tick()); got != "" {
		t.Fatalf("a card with a run going started again: %s", got)
	}
	// After a restart nothing is in memory, but the run moved the card.
	launcher.busy = nil
	b.items[0].Column = "Refinement"
	if got := started(w.Tick()); got != "" {
		t.Fatalf("a restarted watch repeated an action: %s", got)
	}
}

func TestALiveRunHoldsTheCard(t *testing.T) {
	b := &fakeBoard{items: []board.Item{item(10, "Todo", "factory:go")}}
	w, _, cfg := newWatcher(t, b, fakePRs{}, fakeSlots{})
	runs.Write(runs.Dir(cfg.Sandbox.Dir), runs.Run{Branch: "shop-10", PID: os.Getpid()})
	if got := started(w.Tick()); got != "" {
		t.Fatalf("started a card with a live run: %s", got)
	}
}

func TestCardsQueueForSlots(t *testing.T) {
	b := &fakeBoard{items: []board.Item{item(10, "Todo", "factory:go"), item(11, "Todo", "factory:go"), item(12, "Todo", "factory:go")}}
	// One of the two slots is taken by shop-12, which may run anyway.
	w, _, _ := newWatcher(t, b, fakePRs{}, fakeSlots{1: {Number: 1, Branch: "shop-12"}})
	actions := w.Tick()
	if got := started(actions); got != "start:run shop-10, start:run shop-12" {
		t.Fatalf("started %s", got)
	}
	var waiting []string
	for _, a := range actions {
		if !a.Started {
			waiting = append(waiting, a.Card+": "+a.Why)
		}
	}
	if len(waiting) != 1 || !strings.Contains(waiting[0], "shop-11: every slot of shop is taken") {
		t.Fatalf("waiting %v", waiting)
	}
	// The dashboard reads the queue from the file the tick wrote.
	cfg, _ := w.Load()
	queue, ok := ReadQueue(cfg[0].Config)
	if !ok || len(queue.Waiting) != 1 || queue.Waiting[0].Card != "shop-11" || queue.Waiting[0].Automation == "" || queue.At.IsZero() {
		t.Fatalf("queue %+v %v", queue, ok)
	}

	b = &fakeBoard{items: []board.Item{item(10, "Todo", "factory:go")}}
	w, _, _ = newWatcher(t, b, fakePRs{}, fakeSlots{})
	w.Capacity = func() (int, int, error) { return 3, 3, nil }
	if actions := w.Tick(); len(actions) != 1 || actions[0].Started || !strings.Contains(actions[0].Why, "maxSandboxes") {
		t.Fatalf("machine limit: %+v", actions)
	}
}

func TestApprovedCardsFollowTheirPullRequests(t *testing.T) {
	closed := item(22, "Approved")
	closed.State = "CLOSED"
	approval := []board.Comment{{Stage: "approved", CreatedAt: "2026-12-02T10:00:00Z"}}
	b := &fakeBoard{
		items:    []board.Item{item(20, "Approved"), item(21, "Approved"), closed, item(23, "Approved"), item(24, "Approved"), item(25, "Done")},
		comments: map[int][]board.Comment{23: approval, 24: approval},
	}
	prs := fakePRs{
		20: {{State: "MERGED"}, {State: "MERGED"}},
		21: {{State: "MERGED"}, {State: "OPEN"}},
		23: {{State: "OPEN", Feedback: []pipeline.Feedback{{Body: "/mudar use a fila", At: "2026-12-02T11:00:00Z"}}}},
		24: {{State: "OPEN", Feedback: []pipeline.Feedback{{Body: "/mudar antigo", At: "2026-12-02T09:00:00Z"}}}},
		25: {{State: "MERGED"}},
	}
	w, _, _ := newWatcher(t, b, prs, fakeSlots{})
	if got := started(w.Tick()); got != "merged:run shop-20, merged:run shop-22, changes:run shop-23" {
		t.Fatalf("started %s", got)
	}
}

func TestDoneCardsReleaseOnlySlotsWithConfirmedMerges(t *testing.T) {
	b := &fakeBoard{}
	slots := fakeSlots{}
	for n := 1; n <= 5; n++ {
		card := item(n, "Done")
		card.State = "CLOSED"
		b.items = append(b.items, card)
		slots[n] = sandbox.Slot{Number: n, Branch: fmt.Sprintf("shop-%d", n)}
	}
	prs := fakePRs{
		1: {{State: "MERGED"}, {State: "MERGED"}},
		2: {{State: "MERGED"}, {State: "OPEN"}},
		3: {{State: "CLOSED"}},
		5: {{State: "MERGED"}},
	}
	w, launcher, _ := newWatcher(t, b, prs, slots)
	launcher.busy = map[string]bool{"shop-5": true}
	if got := started(w.Tick()); got != "merged:sandbox down shop-1" {
		t.Fatalf("started %s", got)
	}
	delete(slots, 1)
	delete(launcher.busy, "shop-1")
	if got := w.Tick(); len(got) != 0 {
		t.Fatalf("unexpected repeat: %+v", got)
	}
}

func TestTheDailyCostLimitStopsNewRuns(t *testing.T) {
	b := &fakeBoard{items: []board.Item{item(10, "Todo", "factory:go"), item(20, "Approved")}}
	w, _, cfg := newWatcher(t, b, fakePRs{20: {{State: "MERGED"}}}, fakeSlots{})
	cfg.Watch.MaxCostPerDay = 5
	logs := filepath.Join(cfg.Sandbox.Dir, "logs")
	os.MkdirAll(logs, 0o755)
	os.WriteFile(filepath.Join(logs, "shop-30-spec-20261202-091426.json"), []byte(`{"total_cost_usd": 3.5}`), 0o644)
	os.WriteFile(filepath.Join(logs, "shop-30-test-20261202-101426.json"), []byte(`{"total_cost_usd": 2}`), 0o644)
	os.WriteFile(filepath.Join(logs, "shop-30-test-20261201-101426.json"), []byte(`{"total_cost_usd": 100}`), 0o644)
	if cost := CostToday(cfg, w.now()); cost != 5.5 {
		t.Fatalf("cost today %.2f", cost)
	}
	var notes []string
	w.Notify = func(_ *config.Config, title, _ string) { notes = append(notes, title) }
	actions := w.Tick()
	if got := started(actions); got != "merged:run shop-20" {
		t.Fatalf("started %s", got)
	}
	w.Tick()
	if len(notes) != 1 {
		t.Fatalf("notified %d times", len(notes))
	}
}

func TestOffAutomationsAndFactoriesWithoutThem(t *testing.T) {
	b := &fakeBoard{items: []board.Item{item(10, "Todo", "factory:go")}}
	w, _, cfg := newWatcher(t, b, fakePRs{}, fakeSlots{})
	off := false
	for i := range cfg.Automations {
		cfg.Automations[i].Enabled = &off
	}
	if got := started(w.Tick()); got != "" || b.reads != 0 {
		t.Fatalf("started %s, read the board %d times", got, b.reads)
	}
	w.Load = func() ([]*Factory, error) { return nil, errors.New("registry: broken") }
	w.Tick()
	if !strings.Contains(w.Out.(*bytes.Buffer).String(), "registry: broken") {
		t.Fatal("a load error must be told")
	}
}

func TestADryRunStartsNothing(t *testing.T) {
	b := &fakeBoard{items: []board.Item{item(10, "Todo", "factory:go")}}
	w, launcher, _ := newWatcher(t, b, fakePRs{}, fakeSlots{})
	w.DryRun = true
	actions := w.Tick()
	if len(actions) != 1 || !actions[0].Would || actions[0].Started || len(launcher.started) != 0 {
		t.Fatalf("actions %+v started %v", actions, launcher.started)
	}
	if !strings.Contains(w.Out.(*bytes.Buffer).String(), "shop shop-10: start → would start factory run shop-10") {
		t.Fatalf("output %s", w.Out)
	}
}
