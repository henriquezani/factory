package dashboard

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/watch"
)

// Overview is a factory's card on the overview page.
type Overview struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Repos       []string `json:"repos"`
	// Error is why the definition does not load; the rest is then empty.
	Error      string `json:"error,omitempty"`
	BoardError string `json:"boardError,omitempty"`
	SlotsUsed  int    `json:"slotsUsed"`
	SlotsTotal int    `json:"slotsTotal"`
	Running    int    `json:"running"`
	// Queue is what factory watch left waiting at its last look; nil when
	// the watch has not run for this factory lately.
	Queue    []watch.Waiting `json:"queue"`
	NeedsYou int             `json:"needsYou"`
	Gates    int             `json:"gates"`
	// Approved counts the approved cards waiting for their merge.
	Approved  int     `json:"approved"`
	Cost7Days float64 `json:"cost7Days"`
	// Problems are what factory check finds beyond loading: ports taken
	// by two factories and broken skills.
	Problems []string `json:"problems"`
}

// QueueFresh is how old the watch's queue may be and still be shown.
const QueueFresh = 10 * time.Minute

// eachFactory runs fn for every valid factory at once.
func (s *Server) eachFactory(fn func(i int, f *Factory)) {
	var wg sync.WaitGroup
	for i, f := range s.Factories {
		if f.Config == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(i, f)
		}()
	}
	wg.Wait()
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	list := make([]Overview, len(s.Factories))
	problems := s.problems()
	for i, f := range s.Factories {
		list[i] = Overview{Name: f.Name, Error: f.Error, Repos: []string{}, Problems: []string{}}
	}
	s.eachFactory(func(i int, f *Factory) {
		item := &list[i]
		cfg := f.Config
		item.Description, item.Problems = cfg.Description, problems[f.Name]
		for _, repo := range cfg.Repos {
			item.Repos = append(item.Repos, repo.GitHub)
		}
		if cfg.Sandbox.Repo != "" {
			item.SlotsTotal = cfg.Sandbox.Slots
			if taken, err := f.Sandboxes.Slots(); err == nil {
				item.SlotsUsed = len(taken)
			}
		}
		item.Running = len(s.running(f))
		if queue, ok := watch.ReadQueue(cfg); ok && s.now().Sub(queue.At) < QueueFresh {
			item.Queue = queue.Waiting
		}
		item.Cost7Days = CostSince(cfg, s.now().Add(-7*24*time.Hour))
		reading := s.readBoard(f, false)
		item.BoardError = reading.err
		approved := columnName(cfg, cfg.Pipeline.Approved.Column)
		for _, card := range reading.cards {
			switch {
			case card.NeedsYou != nil && card.NeedsYou.Gate != "":
				item.Gates++
			case card.NeedsYou != nil:
				item.NeedsYou++
			case card.Column == approved:
				item.Approved++
			}
		}
	})
	writeJSON(w, http.StatusOK, list)
}

// columnName is the name of the column of the key, "" without one.
func columnName(cfg *config.Config, key string) string {
	if column := cfg.Column(key); column != nil {
		return column.Name
	}
	return ""
}

// InboxItem is something only the user can do, in any factory.
type InboxItem struct {
	// Kind is gate (approve or ask for changes), needs-you (answer) or
	// merge (an approved card's pull requests).
	Kind    string `json:"kind"`
	Factory string `json:"factory"`
	Card    Card   `json:"card"`
}

var kindOrder = []string{"gate", "needs-you", "merge"}

func (s *Server) inbox(w http.ResponseWriter, r *http.Request) {
	found := make([][]InboxItem, len(s.Factories))
	errors := make([]string, len(s.Factories))
	s.eachFactory(func(i int, f *Factory) {
		reading := s.readBoard(f, r.URL.Query().Get("refresh") == "1")
		if reading.err != "" {
			errors[i] = f.Name + ": " + reading.err
		}
		approved := columnName(f.Config, f.Config.Pipeline.Approved.Column)
		for _, card := range reading.cards {
			item := InboxItem{Factory: f.Name, Card: card}
			switch {
			case card.NeedsYou != nil && card.NeedsYou.Gate != "":
				item.Kind = "gate"
			case card.NeedsYou != nil:
				item.Kind = "needs-you"
			case card.Column == approved:
				item.Kind = "merge"
			default:
				continue
			}
			found[i] = append(found[i], item)
		}
	})
	items := []InboxItem{}
	for _, list := range found {
		items = append(items, list...)
	}
	slices.SortStableFunc(items, func(a, b InboxItem) int {
		if order := slices.Index(kindOrder, a.Kind) - slices.Index(kindOrder, b.Kind); order != 0 {
			return order
		}
		return strings.Compare(since(a.Card), since(b.Card))
	})
	result := struct {
		Items  []InboxItem `json:"items"`
		Errors []string    `json:"errors"`
	}{items, []string{}}
	for _, err := range errors {
		if err != "" {
			result.Errors = append(result.Errors, err)
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func since(card Card) string {
	if card.NeedsYou != nil {
		return card.NeedsYou.Since
	}
	return ""
}

// problems are, by factory, what factory check finds beyond loading the
// definition: ports two factories share and broken skills.
func (s *Server) problems() map[string][]string {
	var configs []*config.Config
	result := map[string][]string{}
	for _, f := range s.Factories {
		if f.Config == nil {
			continue
		}
		configs = append(configs, f.Config)
		result[f.Name] = append([]string{}, skillProblems(f.Config)...)
	}
	for _, clash := range config.PortClashes(configs) {
		for _, f := range configs {
			if strings.Contains(clash, ": "+f.Name+" ") || strings.Contains(clash, " and "+f.Name+" ") {
				result[f.Name] = append(result[f.Name], "port clash: "+clash)
			}
		}
	}
	return result
}
