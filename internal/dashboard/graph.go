package dashboard

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/henriquezani/factory/internal/config"
)

// Graph is the resolved pipeline, for the page to draw.
type Graph struct {
	Hash          string      `json:"hash"`
	Extends       string      `json:"extends,omitempty"`
	MaxRejections int         `json:"maxRejections"`
	Start         []StartEdge `json:"start"`
	Stages        []Node      `json:"stages"`
	// Approved, NeedsYou and Done are the columns of the pipeline's ends.
	Approved string `json:"approved"`
	NeedsYou string `json:"needsYou"`
	Done     string `json:"done"`
}

// StartEdge is a start rule: the cards it takes and their first stage.
type StartEdge struct {
	When string `json:"when"`
	To   string `json:"to"`
}

// Node is a stage.
type Node struct {
	Name    string     `json:"name"`
	Agent   string     `json:"agent"`
	Column  string     `json:"column"`
	Sandbox string     `json:"sandbox"`
	Checks  bool       `json:"checks"`
	Edges   []Edge     `json:"edges"`
	Gates   []GateInfo `json:"gates"`
}

// Edge is a result of a stage and where it sends the card: a stage,
// approved, or needs-you:<reason>.
type Edge struct {
	Result string `json:"result"`
	To     string `json:"to"`
	// Limit is the passes allowed (0: none); the limit-th goes to Needs You.
	Limit int `json:"limit"`
}

// GateInfo is a gate of a stage, with where each answer sends the card.
type GateInfo struct {
	Name     string `json:"name"`
	Ask      string `json:"ask"`
	Approved string `json:"approved"`
	Changes  string `json:"changes"`
}

func (s *Server) pipeline(w http.ResponseWriter, r *http.Request, f *Factory) {
	writeJSON(w, http.StatusOK, GraphOf(f.Config))
}

// GraphOf is the factory's resolved pipeline as a graph.
func GraphOf(cfg *config.Config) Graph {
	p := &cfg.Pipeline
	graph := Graph{Hash: p.Hash(), Extends: p.Extends, MaxRejections: p.MaxRejections, Start: []StartEdge{}, Stages: []Node{},
		Approved: columnName(cfg, p.Approved.Column), NeedsYou: columnName(cfg, p.NeedsYou.Column), Done: columnName(cfg, p.Done.Column)}
	if len(p.Start) == 0 && len(p.Stages) > 0 {
		graph.Start = append(graph.Start, StartEdge{When: "todo card", To: p.Stages[0].Name})
	}
	for _, rule := range p.Start {
		graph.Start = append(graph.Start, StartEdge{When: describeWhen(rule.When), To: rule.To})
	}
	for i := range p.Stages {
		stage := &p.Stages[i]
		node := Node{Name: stage.Name, Agent: stage.Agent, Column: columnName(cfg, stage.Column), Sandbox: stage.Sandbox,
			Checks: stage.RunsChecks(), Edges: []Edge{}, Gates: []GateInfo{}}
		if node.Column == "" {
			node.Column = stage.Column
		}
		for _, result := range slices.Sorted(maps.Keys(stage.Next)) {
			node.Edges = append(node.Edges, Edge{Result: result, To: stage.Next[result].To, Limit: p.Limit(stage, result)})
		}
		for _, name := range slices.Sorted(maps.Keys(stage.Gates)) {
			gate := stage.Gates[name]
			info := GateInfo{Name: name, Ask: strings.TrimSpace(gate.Ask), Approved: gate.Approved, Changes: gate.Changes}
			if info.Changes == "" {
				info.Changes = stage.Name
			}
			node.Gates = append(node.Gates, info)
		}
		graph.Stages = append(graph.Stages, node)
	}
	return graph
}

func describeWhen(when *config.Condition) string {
	if when == nil {
		return "todo card"
	}
	var parts []string
	if len(when.Labels) > 0 {
		parts = append(parts, "com "+strings.Join(when.Labels, ", "))
	}
	if len(when.NotLabels) > 0 {
		parts = append(parts, "sem "+strings.Join(when.NotLabels, ", "))
	}
	if when.Repo != "" {
		parts = append(parts, "de "+when.Repo)
	}
	if len(parts) == 0 {
		return "todo card"
	}
	return strings.Join(parts, "; ")
}
