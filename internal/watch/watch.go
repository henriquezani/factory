// Package watch is factory watch: every interval it reads the board of each
// factory, matches each card's state against the factory's automations and
// starts factory run for the cards that match.
//
// It looks only at the state: a card in Todo with a label, an approved card
// whose pull requests were merged. Once a run starts, the card leaves that
// state, so watching again, or after a restart, never repeats an action, and
// nothing is kept between ticks besides the processes it started.
package watch

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/launch"
	"github.com/henriquezani/factory/internal/pipeline"
	"github.com/henriquezani/factory/internal/runs"
	"github.com/henriquezani/factory/internal/sandbox"
)

// Board is what the watch reads of a factory's board.
type Board interface {
	Cards() ([]board.Item, error)
	Comments(config.Card) ([]board.Comment, error)
}

// PullRequests reads a card's pull requests.
type PullRequests interface {
	PullRequests(config.Card) ([]pipeline.PullRequest, error)
}

// Slots reads a factory's taken sandbox slots.
type Slots interface {
	Slots() (map[int]sandbox.Slot, error)
}

// Factory is one factory the watch looks after.
type Factory struct {
	Config    *config.Config
	Board     Board
	PRs       PullRequests
	Sandboxes Slots
}

// Watcher starts the factories' automations.
type Watcher struct {
	// Load returns the factories, read again every tick so a changed
	// definition counts from the next one.
	Load     func() ([]*Factory, error)
	Launcher launch.Launcher
	// Capacity is the machine's full sandboxes and how many it allows (0:
	// no limit); nil is no limit.
	Capacity func() (used, limit int, err error)
	// Notify tells the user, once a day per factory, that its cost limit
	// stopped new runs.
	Notify func(cfg *config.Config, title, message string)
	Now    func() time.Time
	Out    io.Writer
	// DryRun decides without starting anything.
	DryRun bool

	warned map[string]string
}

// Action is what one tick decided for a card.
type Action struct {
	Factory    string
	Card       string
	Automation string
	// Args are the factory command's arguments when it was started.
	Args []string
	// Started is set when the command was started; Would when a dry run
	// would have started it; Why says otherwise why not (waiting for a
	// slot, cost limit).
	Started bool
	Would   bool
	Why     string
}

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Watcher) printf(format string, args ...any) {
	if w.Out != nil {
		fmt.Fprintf(w.Out, "%s "+format, append([]any{w.now().Format("15:04:05")}, args...)...)
	}
}

// Tick looks at every factory once and starts what its automations ask.
func (w *Watcher) Tick() []Action {
	factories, err := w.Load()
	if err != nil {
		w.printf("loading the factories: %v\n", err)
	}
	var actions []Action
	machineUsed, machineLimit := 0, 0
	if w.Capacity != nil {
		if machineUsed, machineLimit, err = w.Capacity(); err != nil {
			w.printf("reading the machine's sandboxes: %v\n", err)
		}
	}
	for _, f := range factories {
		decided := w.factory(f, &machineUsed, machineLimit)
		if !w.DryRun && f.Config.Sandbox.Dir != "" {
			if err := WriteQueue(f.Config, w.now(), decided); err != nil {
				w.printf("%s: writing the queue: %v\n", f.Config.Name, err)
			}
		}
		actions = append(actions, decided...)
	}
	for _, action := range actions {
		if action.Would {
			w.printf("%s %s: %s → would start factory %s\n", action.Factory, action.Card, action.Automation, strings.Join(action.Args, " "))
		} else if action.Started {
			w.printf("%s %s: %s → factory %s\n", action.Factory, action.Card, action.Automation, strings.Join(action.Args, " "))
		} else {
			w.printf("%s %s: %s waits: %s\n", action.Factory, action.Card, action.Automation, action.Why)
		}
	}
	return actions
}

func (w *Watcher) factory(f *Factory, machineUsed *int, machineLimit int) []Action {
	cfg := f.Config
	var automations []config.Automation
	for _, automation := range cfg.Automations {
		if automation.On() {
			automations = append(automations, automation)
		}
	}
	if len(automations) == 0 {
		return nil
	}
	items, err := f.Board.Cards()
	if err != nil {
		w.printf("%s: reading the board: %v\n", cfg.Name, err)
		return nil
	}

	live := map[string]bool{}
	if cfg.Sandbox.Dir != "" {
		list, _ := runs.List(runs.Dir(cfg.Sandbox.Dir))
		for _, run := range list {
			live[run.Branch] = true
		}
	}
	slotted := map[string]bool{}
	if cfg.Sandbox.Repo != "" && f.Sandboxes != nil {
		taken, err := f.Sandboxes.Slots()
		if err != nil {
			w.printf("%s: reading the sandboxes: %v\n", cfg.Name, err)
			return nil
		}
		for _, slot := range taken {
			slotted[slot.Branch] = true
		}
	}
	// Runs of cards that have no slot yet will take one.
	pending := 0
	for branch := range live {
		if !slotted[branch] {
			pending++
		}
	}
	spent := CostToday(cfg, w.now())

	var actions []Action
	for _, item := range items {
		card, ok := cardOf(cfg, item)
		if !ok {
			continue
		}
		// GitHub can move a merged card to Done before the next tick.
		done := cfg.Column(cfg.Pipeline.Done.Column)
		inDone := done != nil && item.Column == done.Name
		automation, ok := w.match(f, card, item, automations, inDone, slotted[card.Branch()])
		if !ok {
			continue
		}
		action := Action{Factory: cfg.Name, Card: card.Ref(), Automation: automation.Name}
		if live[card.Branch()] || w.Launcher.Busy(cfg.Name, card.Ref()) {
			continue
		}
		args := []string{"run", card.Ref()}
		if inDone && automation.When.PullRequest == "merged" && automation.Do.Kind == "done" {
			// Only remove the leftover sandbox. Never restart the pipeline.
			args = []string{"sandbox", "down", card.Ref()}
		} else if automation.Do.From != "" {
			args = append(args, "--from", automation.Do.From)
		}
		needsSlot := automation.Do.Kind == "run" && cfg.Sandbox.Repo == card.Repo.Key && !slotted[card.Branch()]
		switch {
		case automation.Do.Kind == "run" && cfg.Watch.MaxCostPerDay > 0 && spent >= cfg.Watch.MaxCostPerDay:
			action.Why = fmt.Sprintf("today's runs cost US$ %.2f, the limit is US$ %.2f (watch.maxCostPerDay)", spent, cfg.Watch.MaxCostPerDay)
			w.warnCost(cfg, action.Why)
		case needsSlot && len(slotted)+pending >= cfg.Sandbox.Slots:
			action.Why = fmt.Sprintf("every slot of %s is taken or about to be", cfg.Name)
		case needsSlot && machineLimit > 0 && *machineUsed >= machineLimit:
			action.Why = fmt.Sprintf("this machine has the %d sandboxes it allows (maxSandboxes)", machineLimit)
		case w.DryRun:
			action.Would, action.Args = true, args
			if needsSlot {
				pending++
				*machineUsed++
			}
		default:
			if _, err := w.Launcher.Launch(cfg, card.Ref(), "watch-"+automation.Do.Kind, args); err != nil {
				action.Why = err.Error()
				break
			}
			action.Started, action.Args = true, args
			if needsSlot {
				pending++
				*machineUsed++
			}
		}
		actions = append(actions, action)
	}
	return actions
}

// cardOf is the card of a board item of one of the factory's repositories.
func cardOf(cfg *config.Config, item board.Item) (config.Card, bool) {
	for i := range cfg.Repos {
		if strings.EqualFold(cfg.Repos[i].GitHub, item.Repo) {
			return config.Card{Repo: &cfg.Repos[i], Number: item.Number}, true
		}
	}
	return config.Card{}, false
}

// match returns the first automation whose trigger holds for the card. The
// pull requests are read only when the rest of a trigger holds.
func (w *Watcher) match(f *Factory, card config.Card, item board.Item, automations []config.Automation, inDone, hasSlot bool) (config.Automation, bool) {
	cfg := f.Config
	approved := ""
	if column := cfg.Column(cfg.Pipeline.Approved.Column); column != nil {
		approved = column.Name
	}
	for _, automation := range automations {
		when := automation.When
		if when.Repo != "" && when.Repo != card.Repo.Key {
			continue
		}
		if when.Column != "" {
			if column := cfg.Column(when.Column); column == nil || column.Name != item.Column {
				continue
			}
		}
		if slices.ContainsFunc(when.AllLabels(), func(l string) bool { return !slices.Contains(item.Labels, l) }) ||
			slices.ContainsFunc(when.NotLabels, func(l string) bool { return slices.Contains(item.Labels, l) }) {
			continue
		}
		switch when.PullRequest {
		case "":
			if item.State != "OPEN" {
				continue
			}
		case "merged":
			if inDone {
				if !hasSlot || automation.Do.Kind != "done" {
					continue
				}
			} else if item.Column != approved {
				continue
			}
			if inDone || item.State != "CLOSED" {
				prs, err := f.PRs.PullRequests(card)
				if err != nil || len(prs) == 0 || slices.ContainsFunc(prs, func(pr pipeline.PullRequest) bool { return pr.State != "MERGED" }) {
					continue
				}
			}
		case "changes":
			if item.Column != approved || item.State != "OPEN" {
				continue
			}
			comments, err := f.Board.Comments(card)
			if err != nil {
				continue
			}
			approvedAt := ""
			for _, comment := range comments {
				if comment.Stage == cfg.Pipeline.Approved.Marker {
					approvedAt = comment.CreatedAt
				}
			}
			prs, err := f.PRs.PullRequests(card)
			if err != nil || len(pipeline.ChangesAsked(prs, approvedAt)) == 0 {
				continue
			}
		}
		return automation, true
	}
	return config.Automation{}, false
}

func (w *Watcher) warnCost(cfg *config.Config, why string) {
	day := w.now().Format("2006-01-02")
	if w.warned == nil {
		w.warned = map[string]string{}
	}
	if w.warned[cfg.Name] == day {
		return
	}
	w.warned[cfg.Name] = day
	if w.Notify != nil {
		w.Notify(cfg, "Fábrica "+cfg.Name+" parou de começar cards", why)
	}
}

// CostToday sums the cost of the factory's agent sessions whose logs are
// from the day of now, from <sandbox.dir>/logs/<branch>-<stage>-<YYYYMMDD-HHMMSS>.json.
func CostToday(cfg *config.Config, now time.Time) float64 {
	dir := filepath.Join(cfg.Sandbox.Dir, "logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	day := "-" + now.Format("20060102") + "-"
	total := 0.0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") || len(name) < 21 || name[len(name)-21:len(name)-11] != day {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var log struct {
			Cost float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal(data, &log) == nil {
			total += log.Cost
		}
	}
	return total
}

// Queue is what the watch's last tick left waiting in a factory, for the
// dashboard: <sandbox.dir>/watch/queue.json.
type Queue struct {
	At      time.Time `json:"at"`
	Waiting []Waiting `json:"waiting"`
}

// Waiting is a card an automation wants to start and why it cannot yet.
type Waiting struct {
	Card       string `json:"card"`
	Automation string `json:"automation"`
	Why        string `json:"why"`
}

func queuePath(cfg *config.Config) string {
	return filepath.Join(cfg.Sandbox.Dir, "watch", "queue.json")
}

// WriteQueue records the cards of the tick's actions that wait.
func WriteQueue(cfg *config.Config, at time.Time, actions []Action) error {
	queue := Queue{At: at, Waiting: []Waiting{}}
	for _, action := range actions {
		if !action.Started && !action.Would {
			queue.Waiting = append(queue.Waiting, Waiting{Card: action.Card, Automation: action.Automation, Why: action.Why})
		}
	}
	data, err := json.MarshalIndent(queue, "", "  ")
	if err != nil {
		return err
	}
	path := queuePath(cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadQueue reads the queue the watch last wrote; ok is false when there is
// none, as when the watch never ran.
func ReadQueue(cfg *config.Config) (Queue, bool) {
	data, err := os.ReadFile(queuePath(cfg))
	if err != nil {
		return Queue{}, false
	}
	var queue Queue
	if json.Unmarshal(data, &queue) != nil {
		return Queue{}, false
	}
	if queue.Waiting == nil {
		queue.Waiting = []Waiting{}
	}
	return queue, true
}

// Run ticks every interval until stop is closed.
func (w *Watcher) Run(interval time.Duration, stop <-chan struct{}) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		w.Tick()
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}
