package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	factory "github.com/henriquezani/factory"
)

// Target is where a result sends the card. In YAML it is the target alone
// (implementation) or {to: implementation, limit: 3}. In a pipeline that
// extends another, a null target removes the result.
type Target struct {
	To string `yaml:"to"`
	// Limit is how many times the card may take this way since it last
	// left Needs You; the limit-th time sends it to Needs You. Zero means
	// maxRejections for a *:rejected result and no limit otherwise.
	Limit int `yaml:"limit"`
}

// UnmarshalYAML reads a target from a scalar or a mapping.
func (t *Target) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		t.To = node.Value
		return nil
	}
	type plain Target
	return node.Decode((*plain)(t))
}

// Start is the ordered list of entry rules; in YAML also a stage name alone.
type Start []StartRule

// StartRule sends a new card that matches When (any card without When) to
// a stage.
type StartRule struct {
	When *Condition `yaml:"when"`
	To   string     `yaml:"to"`
}

// Condition looks only at the card's issue: never prose for an agent to
// judge, so the way a card takes is always the same.
type Condition struct {
	// Labels must all be on the issue; NotLabels none of them.
	Labels    []string `yaml:"labels"`
	NotLabels []string `yaml:"notLabels"`
	// Repo is the key of the card's repository.
	Repo string `yaml:"repo"`
}

// UnmarshalYAML reads the rules, or a stage name as the only rule.
func (s *Start) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*s = Start{{To: node.Value}}
		return nil
	}
	var rules []StartRule
	if err := node.Decode(&rules); err != nil {
		return err
	}
	*s = rules
	return nil
}

// Gate asks the user, after the stage's agent finished, before the card
// moves on. The user answers on the issue with /aprovar or /mudar <what>.
type Gate struct {
	// Ask is the question posted on the issue.
	Ask string `yaml:"ask"`
	// Approved is where an approval sends the card: by default where the
	// stage's result sends it.
	Approved string `yaml:"approved"`
	// Changes is where a request for changes sends it: by default back to
	// the stage.
	Changes string `yaml:"changes"`
}

// Matches says whether the rule takes a card of the repository with the
// labels.
func (r StartRule) Matches(repo string, labels []string) bool {
	if r.When == nil {
		return true
	}
	for _, label := range r.When.Labels {
		if !slices.Contains(labels, label) {
			return false
		}
	}
	for _, label := range r.When.NotLabels {
		if slices.Contains(labels, label) {
			return false
		}
	}
	return r.When.Repo == "" || r.When.Repo == repo
}

// Entry is the stage a new card of the repository with the labels enters:
// the first start rule that matches, the first stage without rules, and ""
// when no rule matches.
func (p *Pipeline) Entry(repo string, labels []string) string {
	if len(p.Start) == 0 {
		if len(p.Stages) == 0 {
			return ""
		}
		return p.Stages[0].Name
	}
	for _, rule := range p.Start {
		if rule.Matches(repo, labels) {
			return rule.To
		}
	}
	return ""
}

// Limit is how many passes the result of the stage allows (0: no limit).
func (p *Pipeline) Limit(stage *Stage, result string) int {
	target := stage.Next[result]
	if target.Limit > 0 {
		return target.Limit
	}
	if marker, _, _ := strings.Cut(result, " "); strings.HasSuffix(marker, ":rejected") {
		return p.MaxRejections
	}
	return 0
}

// GateMarker is the marker of the comment that asks a gate's question;
// GateMarker + ":approved" and + ":changes" mark an answer given outside
// the issue's comments, such as from the dashboard.
func GateMarker(name string) string { return "gate:" + name }

// PipelineMarker marks the comment that records which pipeline a card's run
// follows.
const PipelineMarker = "pipeline"

// Gate returns the stage that holds the gate with the name, and the gate.
func (p *Pipeline) Gate(name string) (*Stage, Gate, bool) {
	for i := range p.Stages {
		if gate, ok := p.Stages[i].Gates[name]; ok {
			return &p.Stages[i], gate, true
		}
	}
	return nil, Gate{}, false
}

// extend puts this pipeline over base: the scalar fields it sets replace
// base's, needsYou.labels merge by reason, and its stages merge by name. A
// stage of the same name keeps what this one does not set; its next and
// gates merge by key, a null target or a gate without ask removing one;
// remove: true drops the stage; a new name adds a stage at the end.
func (p Pipeline) extend(base Pipeline) (Pipeline, error) {
	merged := base
	merged.Extends = p.Extends
	merged.Stages = nil
	for _, stage := range base.Stages {
		stage.Next = maps.Clone(stage.Next)
		stage.Gates = maps.Clone(stage.Gates)
		merged.Stages = append(merged.Stages, stage)
	}
	merged.NeedsYou.Labels = maps.Clone(base.NeedsYou.Labels)
	if merged.NeedsYou.Labels == nil {
		merged.NeedsYou.Labels = map[string]string{}
	}

	if p.MaxRejections != 0 {
		merged.MaxRejections = p.MaxRejections
	}
	if p.Start != nil {
		merged.Start = p.Start
	}
	if p.Context != "" {
		merged.Context = p.Context
	}
	setString(&merged.Approved.Column, p.Approved.Column)
	setString(&merged.Approved.Marker, p.Approved.Marker)
	setString(&merged.Done.Column, p.Done.Column)
	setString(&merged.NeedsYou.Column, p.NeedsYou.Column)
	setString(&merged.NeedsYou.Marker, p.NeedsYou.Marker)
	for reason, label := range p.NeedsYou.Labels {
		if label == "" {
			delete(merged.NeedsYou.Labels, reason)
		} else {
			merged.NeedsYou.Labels[reason] = label
		}
	}

	for _, stage := range p.Stages {
		index := slices.IndexFunc(merged.Stages, func(s Stage) bool { return s.Name == stage.Name })
		switch {
		case stage.Remove && index < 0:
			return Pipeline{}, fmt.Errorf("pipeline.%s: remove, but %s has no such stage", stage.Name, p.Extends)
		case stage.Remove:
			merged.Stages = slices.Delete(merged.Stages, index, index+1)
		case index < 0:
			merged.Stages = append(merged.Stages, stage)
		default:
			into := &merged.Stages[index]
			setString(&into.Agent, stage.Agent)
			setString(&into.Column, stage.Column)
			setString(&into.Instructions, stage.Instructions)
			setString(&into.Outputs, stage.Outputs)
			setString(&into.Sandbox, stage.Sandbox)
			if stage.Checks != nil {
				into.Checks = stage.Checks
			}
			if stage.PostOnPR != nil {
				into.PostOnPR = stage.PostOnPR
			}
			if into.Next == nil {
				into.Next = map[string]Target{}
			}
			for result, target := range stage.Next {
				if target.To == "" {
					delete(into.Next, result)
				} else {
					into.Next[result] = target
				}
			}
			if into.Gates == nil && len(stage.Gates) > 0 {
				into.Gates = map[string]Gate{}
			}
			for name, gate := range stage.Gates {
				if gate.Ask == "" {
					delete(into.Gates, name)
				} else {
					into.Gates[name] = gate
				}
			}
		}
	}
	return merged, nil
}

func setString(into *string, value string) {
	if value != "" {
		*into = value
	}
}

// resolve replaces the pipeline by the built-in one it extends with its
// changes on top.
func (c *Config) resolvePipeline() error {
	if c.Pipeline.Extends == "" {
		return nil
	}
	content, err := factory.Blueprint(c.Pipeline.Extends)
	if err != nil {
		return fmt.Errorf("pipeline.extends: %w", err)
	}
	var base Pipeline
	decoder := yaml.NewDecoder(strings.NewReader(string(content)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&base); err != nil {
		return fmt.Errorf("built-in pipeline %s: %w", c.Pipeline.Extends, err)
	}
	merged, err := c.Pipeline.extend(base)
	if err != nil {
		return err
	}
	c.Pipeline = merged
	return nil
}

// Hash identifies the pipeline's shape: its stages, agents, columns,
// results, targets, limits, gates and start rules. Prose (context,
// instructions, outputs, questions) is left out, so rewording a stage does
// not count as a new pipeline.
func (p *Pipeline) Hash() string {
	type stage struct {
		Name, Agent, Column string
		Next                map[string]Target
		Gates               []string
	}
	shape := struct {
		Start         Start
		MaxRejections int
		Stages        []stage
	}{Start: p.Start, MaxRejections: p.MaxRejections}
	for _, s := range p.Stages {
		var gates []string
		for _, name := range slices.Sorted(maps.Keys(s.Gates)) {
			gate := s.Gates[name]
			gates = append(gates, name+">"+gate.Approved+"|"+gate.Changes)
		}
		shape.Stages = append(shape.Stages, stage{s.Name, s.Agent, s.Column, s.Next, gates})
	}
	data, _ := json.Marshal(shape)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:12]
}

// Describe writes the pipeline for people: where cards enter, then each
// stage with its agent, column, results and gates.
func (c *Config) Describe() string {
	p := &c.Pipeline
	var b strings.Builder
	from := "its own"
	if p.Extends != "" {
		from = "extends " + p.Extends
	}
	fmt.Fprintf(&b, "Pipeline %s (%s), maxRejections %d\n\nStart:\n", p.Hash(), from, p.MaxRejections)
	if len(p.Start) == 0 && len(p.Stages) > 0 {
		fmt.Fprintf(&b, "  → %s\n", p.Stages[0].Name)
	}
	for _, rule := range p.Start {
		var when []string
		if rule.When != nil {
			if len(rule.When.Labels) > 0 {
				when = append(when, "labels "+strings.Join(rule.When.Labels, ", "))
			}
			if len(rule.When.NotLabels) > 0 {
				when = append(when, "no labels "+strings.Join(rule.When.NotLabels, ", "))
			}
			if rule.When.Repo != "" {
				when = append(when, "repo "+rule.When.Repo)
			}
		}
		if len(when) == 0 {
			when = []string{"any card"}
		}
		fmt.Fprintf(&b, "  %s → %s\n", strings.Join(when, "; "), rule.To)
	}
	for _, stage := range p.Stages {
		column := stage.Column
		if col := c.Column(stage.Column); col != nil {
			column = col.Name
		}
		fmt.Fprintf(&b, "\n%s: %s in %s\n", stage.Name, stage.Agent, column)
		for _, result := range slices.Sorted(maps.Keys(stage.Next)) {
			target := stage.Next[result]
			limit := ""
			if n := p.Limit(&stage, result); n > 0 {
				limit = fmt.Sprintf(" (the %s time: Needs You)", ordinal(n))
			}
			fmt.Fprintf(&b, "  %s → %s%s\n", result, target.To, limit)
		}
		for _, name := range slices.Sorted(maps.Keys(stage.Gates)) {
			gate := stage.Gates[name]
			approved, changes := gate.Approved, gate.Changes
			if approved == "" {
				approved = "where the result goes"
			}
			if changes == "" {
				changes = stage.Name
			}
			fmt.Fprintf(&b, "  gate %s: asks the user; /aprovar → %s, /mudar → %s\n", name, approved, changes)
		}
	}
	return b.String()
}

func ordinal(n int) string {
	switch n {
	case 1:
		return "1st"
	case 2:
		return "2nd"
	case 3:
		return "3rd"
	}
	return fmt.Sprintf("%dth", n)
}

var gateName = regexp.MustCompile(`^[a-z][a-z-]*$`)
