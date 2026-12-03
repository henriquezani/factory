package dashboard

import (
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/pipeline"
)

// MetricsCache is how long the metrics of a factory are reused: they read
// the comments of every finished card.
const MetricsCache = 5 * time.Minute

// Metrics measure a factory over its approved and done cards, from their
// marked comments and the agents' logs.
type Metrics struct {
	Cards []CardMetrics `json:"cards"`
	// Autonomy is the share of approved cards that never stopped in a
	// Needs You other than the manual test; nil without approved cards.
	Autonomy   *float64 `json:"autonomy"`
	Approved   int      `json:"approved"`
	Autonomous int      `json:"autonomous"`
	// The medians of the cycle: from the factory's first comment to the
	// approval, and from the approval to the merge (the issue closing).
	ToApprovedMs int64 `json:"toApprovedMs"`
	ToMergeMs    int64 `json:"toMergeMs"`
	// CostPerCard and RejectionsPerCard are means over the cards.
	CostPerCard       float64        `json:"costPerCard"`
	RejectionsPerCard float64        `json:"rejectionsPerCard"`
	Stages            []StageMetrics `json:"stages"`
	ReadAt            time.Time      `json:"readAt"`
	Error             string         `json:"error,omitempty"`
}

// CardMetrics is one finished card.
type CardMetrics struct {
	Ref        string `json:"ref"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Column     string `json:"column"`
	FirstAt    string `json:"firstAt"`
	ApprovedAt string `json:"approvedAt"`
	MergedAt   string `json:"mergedAt"`
	// Interventions are its Needs You of error, decision or unknown reason.
	Interventions int     `json:"interventions"`
	Rejections    int     `json:"rejections"`
	CostUsd       float64 `json:"costUsd"`
	DurationMs    int64   `json:"durationMs"`
}

// StageMetrics are the agent sessions of one stage over the cards.
type StageMetrics struct {
	Stage         string  `json:"stage"`
	Sessions      int     `json:"sessions"`
	AvgDurationMs int64   `json:"avgDurationMs"`
	AvgCostUsd    float64 `json:"avgCostUsd"`
}

type metricsReading struct {
	metrics Metrics
	readAt  time.Time
}

func (s *Server) metricsRoute(w http.ResponseWriter, r *http.Request, f *Factory) {
	writeJSON(w, http.StatusOK, s.readMetrics(f, r.URL.Query().Get("refresh") == "1"))
}

func (s *Server) readMetrics(f *Factory, refresh bool) Metrics {
	s.mu.Lock()
	if s.metrics == nil {
		s.metrics = map[string]*metricsReading{}
	}
	last := s.metrics[f.Name]
	s.mu.Unlock()
	if last != nil && !refresh && s.now().Sub(last.readAt) < MetricsCache {
		return last.metrics
	}
	metrics := s.measure(f)
	if metrics.Error == "" {
		s.mu.Lock()
		s.metrics[f.Name] = &metricsReading{metrics: metrics, readAt: s.now()}
		s.mu.Unlock()
	}
	return metrics
}

// measure reads the comments of the factory's approved and done cards, a
// closed card's only once, and its logs.
func (s *Server) measure(f *Factory) Metrics {
	cfg := f.Config
	metrics := Metrics{Cards: []CardMetrics{}, Stages: []StageMetrics{}, ReadAt: s.now()}
	items, err := f.Board.Cards()
	if err != nil {
		metrics.Error = err.Error()
		return metrics
	}
	columns := []string{columnName(cfg, cfg.Pipeline.Approved.Column), columnName(cfg, cfg.Pipeline.Done.Column)}
	type found struct {
		item     board.Item
		card     config.Card
		comments []board.Comment
		err      error
	}
	var cards []*found
	for _, item := range items {
		if !slices.Contains(columns, item.Column) {
			continue
		}
		for i := range cfg.Repos {
			if strings.EqualFold(cfg.Repos[i].GitHub, item.Repo) {
				cards = append(cards, &found{item: item, card: config.Card{Repo: &cfg.Repos[i], Number: item.Number}})
			}
		}
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for _, c := range cards {
		key := f.Name + " " + c.card.Ref() + " " + c.item.ClosedAt
		s.mu.Lock()
		cached, ok := s.closed[key]
		s.mu.Unlock()
		if ok {
			c.comments = cached
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			c.comments, c.err = f.Board.Comments(c.card)
			if c.err == nil && c.item.ClosedAt != "" {
				s.mu.Lock()
				if s.closed == nil {
					s.closed = map[string][]board.Comment{}
				}
				s.closed[key] = c.comments
				s.mu.Unlock()
			}
		}()
	}
	wg.Wait()

	var toApproved, toMerge []int64
	stages := map[string]*StageMetrics{}
	var stageOrder []string
	totalCost, totalRejections := 0.0, 0
	for _, c := range cards {
		if c.err != nil {
			metrics.Error = c.err.Error()
			return metrics
		}
		card := CardMetrics{Ref: c.card.Ref(), Title: c.item.Title, URL: c.item.URL, Column: c.item.Column, MergedAt: c.item.ClosedAt}
		approved, worked := false, false
		for _, comment := range c.comments {
			if cfg.Stage(strings.SplitN(comment.Stage, ":", 2)[0]) != nil {
				worked = true
			}
			switch {
			case comment.Stage == board.UserStage || comment.Stage == config.PipelineMarker:
				continue
			case comment.Stage == cfg.Pipeline.Approved.Marker:
				approved = true
				card.ApprovedAt = comment.CreatedAt
			case comment.Stage == cfg.Pipeline.NeedsYou.Marker:
				if reason := pipeline.CommentReason(comment.Body); reason != "teste" {
					card.Interventions++
				}
			case strings.HasSuffix(comment.Stage, ":rejected"):
				card.Rejections++
			}
			if card.FirstAt == "" {
				card.FirstAt = comment.CreatedAt
			}
		}
		if !approved || !worked {
			// A card done by hand: no stage of the factory ran on it.
			continue
		}
		if card.MergedAt != "" && card.MergedAt < card.ApprovedAt {
			card.MergedAt = ""
		}
		history, _ := ReadHistory(cfg, c.card.Branch())
		card.CostUsd, card.DurationMs = history.TotalCostUsd, history.TotalDurationMs
		for _, session := range history.Sessions {
			stage := stages[session.Stage]
			if stage == nil {
				stage = &StageMetrics{Stage: session.Stage}
				stages[session.Stage] = stage
				stageOrder = append(stageOrder, session.Stage)
			}
			stage.Sessions++
			stage.AvgDurationMs += session.DurationMs
			stage.AvgCostUsd += session.CostUsd
		}
		metrics.Approved++
		if card.Interventions == 0 {
			metrics.Autonomous++
		}
		if ms, ok := between(card.FirstAt, card.ApprovedAt); ok {
			toApproved = append(toApproved, ms)
		}
		if ms, ok := between(card.ApprovedAt, card.MergedAt); ok {
			toMerge = append(toMerge, ms)
		}
		totalCost += card.CostUsd
		totalRejections += card.Rejections
		metrics.Cards = append(metrics.Cards, card)
	}
	if metrics.Approved > 0 {
		autonomy := float64(metrics.Autonomous) / float64(metrics.Approved)
		metrics.Autonomy = &autonomy
		metrics.CostPerCard = totalCost / float64(metrics.Approved)
		metrics.RejectionsPerCard = float64(totalRejections) / float64(metrics.Approved)
	}
	metrics.ToApprovedMs, metrics.ToMergeMs = median(toApproved), median(toMerge)
	// The stages in the pipeline's order, then any the pipeline no longer has.
	slices.SortStableFunc(stageOrder, func(a, b string) int { return stageIndex(cfg, a) - stageIndex(cfg, b) })
	for _, name := range stageOrder {
		stage := stages[name]
		stage.AvgDurationMs /= int64(stage.Sessions)
		stage.AvgCostUsd /= float64(stage.Sessions)
		metrics.Stages = append(metrics.Stages, *stage)
	}
	slices.SortStableFunc(metrics.Cards, func(a, b CardMetrics) int { return strings.Compare(b.ApprovedAt, a.ApprovedAt) })
	return metrics
}

func stageIndex(cfg *config.Config, name string) int {
	for i, stage := range cfg.Pipeline.Stages {
		if stage.Name == name {
			return i
		}
	}
	return len(cfg.Pipeline.Stages)
}

func between(from, to string) (int64, bool) {
	start, err1 := time.Parse(time.RFC3339, from)
	end, err2 := time.Parse(time.RFC3339, to)
	if err1 != nil || err2 != nil || end.Before(start) {
		return 0, false
	}
	return end.Sub(start).Milliseconds(), true
}

func median(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return values[middle]
	}
	return (values[middle-1] + values[middle]) / 2
}
