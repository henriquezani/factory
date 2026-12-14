// Package config loads factory.yaml, the declarative description of a
// factory: the board, the repositories, the sandbox and the pipeline.
package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	factory "github.com/henriquezani/factory"
	"github.com/henriquezani/factory/internal/skills"
)

// SchemaVersion is the factory.yaml format this binary reads.
const SchemaVersion = "v1"

// DefinitionDir is the directory a repository keeps its factory in.
const DefinitionDir = ".factory"

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Config is a whole factory.yaml.
type Config struct {
	// Path is the factory.yaml file; Root is its directory, the factory's
	// definition, where agents/<name>.md replace or add to the default agents.
	Path string `yaml:"-"`
	Root string `yaml:"-"`

	// SchemaVersion is the format the file was written for (v1).
	SchemaVersion string `yaml:"schemaVersion"`
	// Name identifies the factory among the registered ones.
	Name        string `yaml:"name"`
	Description string `yaml:"description"`

	Board    Board    `yaml:"board"`
	Repos    []Repo   `yaml:"repos"`
	Sandbox  Sandbox  `yaml:"sandbox"`
	Pipeline Pipeline `yaml:"pipeline"`
	// Executor says which agent CLI runs the stages; Claude is how the
	// claude one runs.
	Executor Executor `yaml:"executor"`
	Claude   Claude   `yaml:"claude"`
	// Publish is how the factory opens a card's pull requests.
	Publish Publish `yaml:"publish"`
	// Automations are what factory watch starts by itself.
	Automations []Automation `yaml:"automations"`
	// Watch limits what factory watch starts for this factory.
	Watch Watch `yaml:"watch"`
	// Agents tunes agents without replacing their files: agents.<name>.model.
	Agents map[string]AgentSettings `yaml:"agents"`
	// Notify is a shell command run when a card stops in Needs You, with
	// FACTORY_TITLE and FACTORY_MESSAGE in its environment.
	Notify string `yaml:"notify"`
}

// Board is the GitHub project the cards live on.
type Board struct {
	Owner       string   `yaml:"owner"`
	Project     int      `yaml:"project"`
	StatusField string   `yaml:"statusField"`
	Columns     []Column `yaml:"columns"`
	Labels      []Label  `yaml:"labels"`
	// Markers is no longer read: the markers come from the pipeline (see
	// Config.Markers). It stays only to explain the change to old files.
	Markers []string `yaml:"markers" schema:"-"`
}

// Column is an option of the board's Status field.
type Column struct {
	Key         string `yaml:"key"`
	Name        string `yaml:"name"`
	Color       string `yaml:"color"`
	Description string `yaml:"description"`
}

// Label is created in every repository by board setup.
type Label struct {
	Name        string `yaml:"name"`
	Color       string `yaml:"color"`
	Description string `yaml:"description"`
}

// Repo is a repository whose issues are cards.
type Repo struct {
	Key string `yaml:"key"`
	// GitHub is owner/name.
	GitHub string `yaml:"github"`
	// Path is the user's main checkout.
	Path string `yaml:"path"`
	Base string `yaml:"base"`
	// Branch is the card's branch, with {n} for the issue number
	// (shop-{n}); a card is named like its branch.
	Branch string `yaml:"branch"`
	// Default repositories also take a bare number as a card.
	Default bool `yaml:"default"`
	// Checks are this repository's own checks, run in the worktree of its
	// cards after sandbox.checks (which only run for the cards of
	// sandbox.repo, or for every card when there is no sandbox.repo).
	Checks []Check `yaml:"checks"`
}

// Sandbox describes how a card of Sandbox.Repo gets an environment of its own.
type Sandbox struct {
	Repo     string         `yaml:"repo"`
	Dir      string         `yaml:"dir"`
	Slots    int            `yaml:"slots"`
	PortStep int            `yaml:"portStep"`
	Ports    map[string]int `yaml:"ports"`
	// EnvFile is copied from the main checkout and then gets Env.
	EnvFile string            `yaml:"envFile"`
	Env     map[string]string `yaml:"env"`
	// Copy lists paths copied from the main checkout (cp -a --reflink=auto).
	Copy  []string `yaml:"copy"`
	Files []File   `yaml:"files"`
	// Exec is the prefix of sandbox exec; {tty} becomes -T without a terminal.
	Exec  string   `yaml:"exec"`
	Up    []string `yaml:"up"`
	Start []string `yaml:"start"`
	Down  []string `yaml:"down"`
	Show  []string `yaml:"show"`
	// Status are shell commands run in the worktree whose output tells how
	// the sandbox is (docker compose ps), shown by the dashboard.
	Status []string `yaml:"status"`
	// Checks are run by the factory before a stage with checks: true, all
	// of them even after a failure; the agent gets their results. They run
	// for the cards of Repo only (for every card when Repo is empty); the
	// other repositories declare theirs in repos[].checks.
	Checks []Check `yaml:"checks"`
	// UpTimeout bounds each up and start step (30m by default).
	UpTimeout Duration `yaml:"upTimeout"`
	// KeepOnFailure keeps the sandbox of a card that stops on an error, for
	// you to look at (true by default).
	KeepOnFailure *bool             `yaml:"keepOnFailure"`
	Options       map[string]Option `yaml:"options"`
}

// Check is one command whose result the factory hands to an agent.
type Check struct {
	Name string `yaml:"name"`
	// Run is a shell command run in the worktree, with the placeholders of
	// the sandbox steps.
	Run string `yaml:"run"`
	// Timeout is 15m by default.
	Timeout Duration `yaml:"timeout"`
}

// File is written by sandbox up.
type File struct {
	Path    string `yaml:"path"`
	Content string `yaml:"content"`
}

// Option is a flag of sandbox up (--agent) that adds worktrees and steps.
type Option struct {
	Description string `yaml:"description"`
	// Worktrees are repository keys checked out next to the sandbox on the
	// card's branch.
	Worktrees []string          `yaml:"worktrees"`
	Env       map[string]string `yaml:"env"`
	Up        []string          `yaml:"up"`
	Start     []string          `yaml:"start"`
	Down      []string          `yaml:"down"`
	Show      []string          `yaml:"show"`
	Checks    []Check           `yaml:"checks"`
}

// Pipeline is the path of a card through the agents.
type Pipeline struct {
	// Extends names a built-in pipeline (default) this one changes: see
	// pipeline.go for how the two are put together.
	Extends       string `yaml:"extends"`
	MaxRejections int    `yaml:"maxRejections"`
	// Start says where a new card enters; the first stage when empty.
	Start    Start    `yaml:"start"`
	Stages   []Stage  `yaml:"stages"`
	Approved Approved `yaml:"approved"`
	NeedsYou NeedsYou `yaml:"needsYou"`
	// Done is where a card goes when its pull requests are merged.
	Done Done `yaml:"done"`
	// Context is given to every agent: what is specific to the project.
	Context string `yaml:"context"`
}

// Stage runs one agent with the card in one column.
type Stage struct {
	Name   string `yaml:"name"`
	Agent  string `yaml:"agent"`
	Column string `yaml:"column"`
	// Instructions are added to the agent's prompt for this project.
	Instructions string `yaml:"instructions"`
	// Outputs says what the stage's comment must contain, for the next
	// stages; it goes into the prompt.
	Outputs string `yaml:"outputs"`
	// Next maps a RESULT (also the marker it leaves) to where the card goes:
	// a stage name, "approved" or "needs-you:<reason>", with an optional
	// limit of passes.
	Next map[string]Target `yaml:"next"`
	// Gates ask the user before the card leaves the stage.
	Gates map[string]Gate `yaml:"gates"`
	// Sandbox is what the stage needs: worktree (only the card's
	// worktrees) or full (the slot, its ports and the up steps; the
	// default).
	Sandbox string `yaml:"sandbox"`
	// Checks has the factory run the card's checks (sandbox.checks and
	// repos[].checks, see Config.ChecksOf) before the agent and put their
	// results in its prompt.
	Checks *bool `yaml:"checks"`
	// PostOnPR copies the stage's comment to the card's open pull requests
	// as a review comment.
	PostOnPR *bool `yaml:"postOnPR"`
	// Remove, in a pipeline that extends another, drops the stage.
	Remove bool `yaml:"remove"`
}

// Approved is the end of the pipeline: push and pull request.
type Approved struct {
	Column string `yaml:"column"`
	Marker string `yaml:"marker"`
}

// Done is the column of a card whose pull requests are merged.
type Done struct {
	Column string `yaml:"column"`
}

// NeedsYou is where a card waits for the user.
type NeedsYou struct {
	Column string `yaml:"column"`
	Marker string `yaml:"marker"`
	// Labels maps a reason (teste, decisão, erro) to its label.
	Labels map[string]string `yaml:"labels"`
}

// Automation tells factory watch to act on the cards whose state matches
// When. It looks at the state, not at events: once the action starts, the
// state stops matching, so watching again never repeats it.
type Automation struct {
	Name string `yaml:"name"`
	// Enabled is true by default; false keeps the automation written but
	// off.
	Enabled *bool   `yaml:"enabled"`
	When    Trigger `yaml:"when"`
	Do      Action  `yaml:"do"`
}

// On says whether the automation is enabled.
func (a Automation) On() bool { return a.Enabled == nil || *a.Enabled }

// Trigger is a state of a card. Every field set must hold.
type Trigger struct {
	// Label is one label, Labels several: all must be on the issue.
	Label  string   `yaml:"label"`
	Labels []string `yaml:"labels"`
	// NotLabels must not be on the issue.
	NotLabels []string `yaml:"notLabels"`
	// Column is the card's column (key or name).
	Column string `yaml:"column"`
	// Repo is the key of the card's repository.
	Repo string `yaml:"repo"`
	// PullRequest looks at an approved card's pull requests: merged (all
	// of them, or the issue closed) or changes (asked after the approval).
	PullRequest string `yaml:"pullRequest"`
}

// AllLabels are Label and Labels together.
func (t Trigger) AllLabels() []string {
	if t.Label == "" {
		return t.Labels
	}
	return append([]string{t.Label}, t.Labels...)
}

// Action is what an automation does: run (factory run <card>), done (the
// same: factory run finishes an approved card whose pull requests are
// merged), or {run: {from: <stage>}}.
type Action struct {
	Kind string
	From string
}

// UnmarshalYAML reads run, done or {run: {from: <stage>}}.
func (a *Action) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		a.Kind = node.Value
		return nil
	}
	var mapping struct {
		Run *struct {
			From string `yaml:"from"`
		} `yaml:"run"`
	}
	if err := node.Decode(&mapping); err != nil {
		return err
	}
	if mapping.Run == nil {
		return fmt.Errorf("line %d: do is run, done or {run: {from: <stage>}}", node.Line)
	}
	a.Kind, a.From = "run", mapping.Run.From
	return nil
}

// Watch limits factory watch for this factory.
type Watch struct {
	// MaxCostPerDay stops starting runs once the day's sessions cost this
	// much (in US$, from the logs); 0 is no limit.
	MaxCostPerDay float64 `yaml:"maxCostPerDay"`
}

// Publish is how a card's pull requests are opened.
type Publish struct {
	// Open is when: "approved" (the default) opens them when the card is
	// approved; a stage's name opens them as drafts right after that stage,
	// and approval marks them ready.
	Open string `yaml:"open"`
	// Labels are added to every pull request, with the factory's own
	// factory:<name>.
	Labels []string `yaml:"labels"`
	// Reviewers are asked to review when the pull requests are ready.
	Reviewers []string `yaml:"reviewers"`
	// Changes is the stage a request for changes on an approved card's pull
	// request sends it back to: implementation when there is one, the
	// first stage otherwise.
	Changes string `yaml:"changes"`
}

// FactoryLabel is the label on every issue and pull request of the factory.
func (c *Config) FactoryLabel() string { return "factory:" + c.Name }

// PRChangesMarker marks the comment that brings a request for changes from
// a pull request to the card.
const PRChangesMarker = "pr-changes"

// AgentSettings change an agent for this factory.
type AgentSettings struct {
	// Model replaces the model: of the agent's frontmatter (sonnet, opus,
	// haiku or a model id).
	Model string `yaml:"model"`
}

// The agent CLIs that can run a stage.
const (
	ProviderClaude = "claude"
	ProviderCodex  = "codex"
)

// Providers are the valid values of executor.provider.
var Providers = []string{ProviderClaude, ProviderCodex}

// Executor chooses the agent CLI that runs the stages.
type Executor struct {
	// Provider is claude (the default) or codex.
	Provider string `yaml:"provider"`
	// Codex is how the codex provider runs; ignored with another provider.
	Codex Codex `yaml:"codex"`
}

// Codex is how agents are run with codex exec.
type Codex struct {
	Command string `yaml:"command"`
	// Args come right after codex exec; they set the sandbox.
	Args []string `yaml:"args"`
	// Model is the model of every agent, over agents.<name>.model.
	Model string `yaml:"model"`
}

// Claude is how agents are run with Claude Code.
type Claude struct {
	Command string   `yaml:"command"`
	Args    []string `yaml:"args"`
	// Plugin is the plugin name, the prefix of the agents (factory:analyst).
	Plugin string `yaml:"plugin"`
}

// What a stage needs of the sandbox.
const (
	SandboxWorktree = "worktree"
	SandboxFull     = "full"
)

// Needs is what the stage needs of the sandbox: worktree or full.
func (s *Stage) Needs() string {
	if s.Sandbox == "" {
		return SandboxFull
	}
	return s.Sandbox
}

// PostsOnPR says whether the stage's comment goes to the pull requests.
func (s *Stage) PostsOnPR() bool { return s.PostOnPR != nil && *s.PostOnPR }

// RunsChecks says whether the factory runs the checks before the stage.
func (s *Stage) RunsChecks() bool { return s.Checks != nil && *s.Checks }

// Duration is a time.Duration written as 30m or 1h30m.
type Duration time.Duration

// UnmarshalYAML reads 30m, 90s or 1h30m.
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	parsed, err := time.ParseDuration(node.Value)
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration like 30m or 1h30m", node.Line, node.Value)
	}
	*d = Duration(parsed)
	return nil
}

// MarshalYAML writes the duration back as text.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// Targets of Stage.Next that are not stages.
const (
	TargetApproved = "approved"
	TargetNeedsYou = "needs-you:"
)

// Discover looks for .factory/factory.yaml in dir and in each directory
// above it, the way git finds .git, and returns the first one found.
func Discover(dir string) (string, bool) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for {
		candidate := filepath.Join(dir, DefinitionDir, "factory.yaml")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// FactoryFile returns the factory.yaml of a path that is either the file itself or
// the definition directory holding it.
func FactoryFile(path string) string {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return filepath.Join(path, "factory.yaml")
	}
	return path
}

// Load reads and validates a factory.yaml, or the one in a definition
// directory.
func Load(path string) (*Config, error) {
	path, err := filepath.Abs(FactoryFile(path))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cfg.Path = path
	cfg.Root = filepath.Dir(path)
	if err := cfg.checkSchemaVersion(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := cfg.resolvePipeline(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &cfg, nil
}

// checkSchemaVersion comes before everything else: a file written for
// another format would only produce confusing errors.
func (c *Config) checkSchemaVersion() error {
	switch c.SchemaVersion {
	case SchemaVersion:
		return nil
	case "":
		return fmt.Errorf("schemaVersion is missing; add `schemaVersion: %s` at the top", SchemaVersion)
	default:
		return fmt.Errorf("schemaVersion %q is not one this factory binary reads (it reads %s); update the binary or the file", c.SchemaVersion, SchemaVersion)
	}
}

// Markers are the markers a factory comment can carry
// (<!-- factory:<marker> -->): the first word of every result the stages
// follow, the approved and needs-you markers, the question and answers of
// every gate, and the pipeline marker.
func (c *Config) Markers() []string {
	var markers []string
	add := func(marker string) {
		if marker != "" && !slices.Contains(markers, marker) {
			markers = append(markers, marker)
		}
	}
	for _, stage := range c.Pipeline.Stages {
		for _, result := range slices.Sorted(maps.Keys(stage.Next)) {
			marker, _, _ := strings.Cut(result, " ")
			add(marker)
		}
	}
	add(c.Pipeline.NeedsYou.Marker)
	add(c.Pipeline.Approved.Marker)
	for _, stage := range c.Pipeline.Stages {
		for _, name := range slices.Sorted(maps.Keys(stage.Gates)) {
			add(GateMarker(name))
			add(GateMarker(name) + ":approved")
			add(GateMarker(name) + ":changes")
		}
	}
	add(PipelineMarker)
	add(PRChangesMarker)
	return markers
}

func (c *Config) applyDefaults() {
	if c.Board.StatusField == "" {
		c.Board.StatusField = "Status"
	}
	for i := range c.Repos {
		c.Repos[i].Path = expandHome(c.Repos[i].Path)
		if c.Repos[i].Base == "" {
			c.Repos[i].Base = "master"
		}
		defaultTimeouts(c.Repos[i].Checks)
	}
	c.Sandbox.Dir = expandHome(c.Sandbox.Dir)
	if c.Sandbox.Slots == 0 {
		c.Sandbox.Slots = 1
	}
	if c.Sandbox.UpTimeout == 0 {
		c.Sandbox.UpTimeout = Duration(30 * time.Minute)
	}
	if c.Sandbox.KeepOnFailure == nil {
		keep := true
		c.Sandbox.KeepOnFailure = &keep
	}
	defaultTimeouts(c.Sandbox.Checks)
	for _, option := range c.Sandbox.Options {
		defaultTimeouts(option.Checks)
	}
	if c.Pipeline.Done.Column == "" && c.Column("done") != nil {
		c.Pipeline.Done.Column = "done"
	}
	if c.Publish.Open == "" {
		c.Publish.Open = TargetApproved
	}
	if c.Publish.Changes == "" && len(c.Pipeline.Stages) > 0 {
		c.Publish.Changes = c.Pipeline.Stages[0].Name
		if c.Stage("implementation") != nil {
			c.Publish.Changes = "implementation"
		}
	}
	if c.Pipeline.MaxRejections == 0 {
		c.Pipeline.MaxRejections = 3
	}
	if c.Executor.Provider == "" {
		c.Executor.Provider = ProviderClaude
	}
	if c.Executor.Codex.Command == "" {
		c.Executor.Codex.Command = "codex"
	}
	// Uma lista vazia escrita no arquivo (args: []) é uma escolha, e fica.
	if c.Executor.Codex.Args == nil {
		c.Executor.Codex.Args = []string{"--sandbox", "workspace-write"}
	}
	if c.Claude.Command == "" {
		c.Claude.Command = "claude"
	}
	if c.Claude.Plugin == "" {
		c.Claude.Plugin = "factory"
	}
}

// defaultTimeouts gives 15m to the checks without a timeout.
func defaultTimeouts(checks []Check) {
	for i := range checks {
		if checks[i].Timeout == 0 {
			checks[i].Timeout = Duration(15 * time.Minute)
		}
	}
}

// RunsSandboxChecks says whether the cards of the repository run
// sandbox.checks and those of the options: the cards of sandbox.repo, or
// every card when the factory has no sandbox.repo.
func (c *Config) RunsSandboxChecks(repoKey string) bool {
	return c.Sandbox.Repo == "" || c.Sandbox.Repo == repoKey
}

// ChecksOf lists the checks of the card, in the order they run:
// sandbox.checks and those of the given options, when the card's
// repository runs them, then the repository's own repos[].checks.
func (c *Config) ChecksOf(card Card, options []string) []Check {
	var checks []Check
	if c.RunsSandboxChecks(card.Repo.Key) {
		checks = slices.Clone(c.Sandbox.Checks)
		for _, name := range options {
			checks = append(checks, c.Sandbox.Options[name].Checks...)
		}
	}
	if repo := c.Repo(card.Repo.Key); repo != nil {
		checks = append(checks, repo.Checks...)
	}
	return checks
}

func (c *Config) validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if !namePattern.MatchString(c.Name) {
		add("name is required: lowercase letters, digits and hyphens (it names the factory among the registered ones)")
	}
	if len(c.Board.Markers) > 0 {
		add("board.markers is no longer used: the markers come from the pipeline's results; remove it")
	}
	if c.Board.Owner == "" || c.Board.Project == 0 {
		add("board.owner and board.project are required")
	}
	if !slices.Contains(Providers, c.Executor.Provider) {
		add("executor.provider is one of %s, not %q", strings.Join(Providers, ", "), c.Executor.Provider)
	}
	if len(c.Repos) == 0 {
		add("repos: at least one repository")
	}
	defaults := 0
	for _, repo := range c.Repos {
		if repo.Key == "" || repo.GitHub == "" || repo.Path == "" {
			add("repos: key, github and path are required")
		}
		if strings.Count(repo.Branch, "{n}") != 1 {
			add("repos.%s.branch must have {n} once", repo.Key)
		}
		if repo.Default {
			defaults++
		}
	}
	if defaults > 1 {
		add("repos: only one repository can be the default")
	}
	checks := slices.Clone(c.Sandbox.Checks)
	for _, option := range c.Sandbox.Options {
		checks = append(checks, option.Checks...)
	}
	seenChecks := map[string]bool{}
	for _, check := range checks {
		if check.Name == "" || strings.TrimSpace(check.Run) == "" {
			add("sandbox.checks: every check needs name and run")
		}
		if seenChecks[check.Name] {
			add("sandbox.checks: %q is declared twice", check.Name)
		}
		seenChecks[check.Name] = true
	}
	for _, repo := range c.Repos {
		// Os nomes só precisam ser únicos entre checks que rodam juntos.
		seen := map[string]bool{}
		if c.RunsSandboxChecks(repo.Key) {
			seen = maps.Clone(seenChecks)
		}
		own := map[string]bool{}
		for _, check := range repo.Checks {
			if check.Name == "" || strings.TrimSpace(check.Run) == "" {
				add("repos.%s.checks: every check needs name and run", repo.Key)
			}
			if seen[check.Name] || own[check.Name] {
				add("repos.%s.checks: %q is declared twice", repo.Key, check.Name)
			}
			own[check.Name] = true
		}
	}
	if c.Sandbox.Repo != "" {
		if c.Repo(c.Sandbox.Repo) == nil {
			add("sandbox.repo: unknown repository %q", c.Sandbox.Repo)
		}
		if c.Sandbox.Dir == "" {
			add("sandbox.dir is required")
		}
		for name, option := range c.Sandbox.Options {
			for _, key := range option.Worktrees {
				if c.Repo(key) == nil {
					add("sandbox.options.%s: unknown repository %q", name, key)
				}
			}
		}
	}

	agents, err := factory.Agents(c.Root)
	if err != nil {
		add("%v", err)
	}
	if agents != nil {
		names := slices.Sorted(maps.Keys(agents))
		for name := range c.Agents {
			if agents[name] == nil {
				add("agents.%s: no agent named %s (defaults: %s; or add agents/%s.md)", name, name, strings.Join(factory.DefaultAgents(), ", "), name)
			}
		}
		for _, problem := range skills.Check(c.Root, names) {
			add("%s", problem)
		}
	}
	stages := map[string]bool{}
	for _, stage := range c.Pipeline.Stages {
		if stages[stage.Name] {
			add("pipeline: stage %q is declared twice", stage.Name)
		}
		stages[stage.Name] = true
		if c.Column(stage.Column) == nil {
			add("pipeline.%s: unknown column %q", stage.Name, stage.Column)
		}
		if stage.Agent == "" {
			add("pipeline.%s: agent is required", stage.Name)
		} else if agents != nil && agents[stage.Agent] == nil {
			add("pipeline.%s: unknown agent %q (defaults: %s; or add agents/%s.md to the definition)", stage.Name, stage.Agent, strings.Join(factory.DefaultAgents(), ", "), stage.Agent)
		}
	}
	validTarget := func(target string) bool {
		return stages[target] || target == TargetApproved || strings.HasPrefix(target, TargetNeedsYou)
	}
	for _, stage := range c.Pipeline.Stages {
		if len(stage.Next) == 0 {
			add("pipeline.%s: next is required (where each RESULT sends the card)", stage.Name)
		}
		for _, result := range slices.Sorted(maps.Keys(stage.Next)) {
			target := stage.Next[result]
			switch {
			case target.To == "":
				add("pipeline.%s.next[%s]: no target", stage.Name, result)
			case !validTarget(target.To):
				add("pipeline.%s.next[%s]: unknown target %q", stage.Name, result, target.To)
			}
			if target.Limit < 0 {
				add("pipeline.%s.next[%s]: limit must be 1 or more", stage.Name, result)
			}
		}
		if len(stage.Gates) > 1 {
			add("pipeline.%s: one gate per stage", stage.Name)
		}
		for name, gate := range stage.Gates {
			if !gateName.MatchString(name) {
				add("pipeline.%s.gates.%s: a gate's name has lowercase letters and hyphens", stage.Name, name)
			}
			if strings.TrimSpace(gate.Ask) == "" {
				add("pipeline.%s.gates.%s: ask is required", stage.Name, name)
			}
			for _, target := range []string{gate.Approved, gate.Changes} {
				if target != "" && !validTarget(target) {
					add("pipeline.%s.gates.%s: unknown target %q", stage.Name, name, target)
				}
			}
		}
		if stage.Remove {
			add("pipeline.%s: remove only works in a pipeline that extends another", stage.Name)
		}
		if stage.Sandbox != "" && stage.Sandbox != SandboxWorktree && stage.Sandbox != SandboxFull {
			add("pipeline.%s: sandbox is %s or %s, not %q", stage.Name, SandboxWorktree, SandboxFull, stage.Sandbox)
		}
	}
	automationNames := map[string]bool{}
	for i, automation := range c.Automations {
		where := fmt.Sprintf("automations[%d]", i)
		if automation.Name != "" {
			where = "automations." + automation.Name
		}
		if automation.Name == "" || automationNames[automation.Name] {
			add("%s: every automation needs a name of its own", where)
		}
		automationNames[automation.Name] = true
		switch automation.Do.Kind {
		case "run", "done":
		default:
			add("%s: do is run, done or {run: {from: <stage>}}, not %q", where, automation.Do.Kind)
		}
		if automation.Do.From != "" && !stages[automation.Do.From] {
			add("%s: unknown stage %q", where, automation.Do.From)
		}
		when := automation.When
		if when.Column != "" && c.Column(when.Column) == nil {
			add("%s: unknown column %q", where, when.Column)
		}
		if when.Repo != "" && c.Repo(when.Repo) == nil {
			add("%s: unknown repository %q", where, when.Repo)
		}
		if when.PullRequest != "" && when.PullRequest != "merged" && when.PullRequest != "changes" {
			add("%s: pullRequest is merged or changes, not %q", where, when.PullRequest)
		}
		if len(when.AllLabels()) == 0 && when.Column == "" && when.PullRequest == "" {
			add("%s: when needs a label, a column or pullRequest, or it would run every card", where)
		}
	}
	if c.Publish.Open != TargetApproved && !stages[c.Publish.Open] {
		add("publish.open: %q is not approved nor a stage", c.Publish.Open)
	}
	if c.Publish.Changes != "" && !stages[c.Publish.Changes] {
		add("publish.changes: unknown stage %q", c.Publish.Changes)
	}
	if c.Pipeline.Done.Column != "" && c.Column(c.Pipeline.Done.Column) == nil {
		add("pipeline.done: unknown column %q", c.Pipeline.Done.Column)
	}
	for i, rule := range c.Pipeline.Start {
		if !stages[rule.To] {
			add("pipeline.start[%d]: unknown stage %q", i, rule.To)
		}
		if rule.When != nil && rule.When.Repo != "" && c.Repo(rule.When.Repo) == nil {
			add("pipeline.start[%d]: unknown repository %q", i, rule.When.Repo)
		}
	}
	if len(c.Pipeline.Stages) > 0 {
		for _, column := range []string{c.Pipeline.Approved.Column, c.Pipeline.NeedsYou.Column} {
			if c.Column(column) == nil {
				add("pipeline: unknown column %q", column)
			}
		}
		for _, problem := range c.graphProblems() {
			add("%s", problem)
		}
	}

	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// graphProblems checks the pipeline as a graph: every stage is reached from
// the first one, and every stage can still lead to approved, so no card is
// sent where it can only loop or stop.
func (c *Config) graphProblems() []string {
	var problems []string
	reached := map[string]bool{}
	var queue []string
	for _, rule := range c.Pipeline.Start {
		queue = append(queue, rule.To)
	}
	if len(queue) == 0 {
		queue = []string{c.Pipeline.Stages[0].Name}
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if reached[name] {
			continue
		}
		reached[name] = true
		if stage := c.Stage(name); stage != nil {
			for _, target := range stage.Next {
				queue = append(queue, target.To)
			}
			for _, gate := range stage.Gates {
				queue = append(queue, gate.Approved, gate.Changes)
			}
		}
	}
	approves := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, stage := range c.Pipeline.Stages {
			if approves[stage.Name] {
				continue
			}
			for _, target := range stage.Next {
				if target.To == TargetApproved || approves[target.To] {
					approves[stage.Name] = true
					changed = true
					break
				}
			}
		}
	}
	for _, stage := range c.Pipeline.Stages {
		if !reached[stage.Name] {
			problems = append(problems, fmt.Sprintf("pipeline.%s: no stage leads to it from where cards start", stage.Name))
		}
		if !approves[stage.Name] {
			problems = append(problems, fmt.Sprintf("pipeline.%s: no path from it reaches approved", stage.Name))
		}
	}
	return problems
}

// Ports are the host ports the factory's sandboxes take, each with what
// takes it: every port of every slot, and the main checkout's (slot 0).
func (c *Config) Ports() map[int]string {
	ports := map[int]string{}
	if c.Sandbox.Repo == "" {
		return ports
	}
	for slot := 0; slot <= c.Sandbox.Slots; slot++ {
		for _, name := range slices.Sorted(maps.Keys(c.Sandbox.Ports)) {
			port := c.Sandbox.Ports[name] + slot*c.Sandbox.PortStep
			ports[port] = fmt.Sprintf("%s %s (slot %d)", c.Name, name, slot)
		}
	}
	return ports
}

// PortClashes lists the ports that two of the factories would both take.
func PortClashes(factories []*Config) []string {
	taken := map[int]string{}
	var clashes []string
	for _, cfg := range factories {
		ports := cfg.Ports()
		for _, port := range slices.Sorted(maps.Keys(ports)) {
			if owner, ok := taken[port]; ok && !strings.HasPrefix(owner, cfg.Name+" ") {
				clashes = append(clashes, fmt.Sprintf("port %d: %s and %s", port, owner, ports[port]))
				continue
			}
			taken[port] = ports[port]
		}
	}
	return clashes
}

// Repo returns the repository with the key, or nil.
func (c *Config) Repo(key string) *Repo {
	for i := range c.Repos {
		if c.Repos[i].Key == key {
			return &c.Repos[i]
		}
	}
	return nil
}

// Column finds a column by key or name, ignoring case in the name.
func (c *Config) Column(keyOrName string) *Column {
	for i := range c.Board.Columns {
		column := &c.Board.Columns[i]
		if column.Key == keyOrName || strings.EqualFold(column.Name, keyOrName) {
			return column
		}
	}
	return nil
}

// Stage returns the pipeline stage with the name, or nil.
func (c *Config) Stage(name string) *Stage {
	for i := range c.Pipeline.Stages {
		if c.Pipeline.Stages[i].Name == name {
			return &c.Pipeline.Stages[i]
		}
	}
	return nil
}

// Card is an issue of one of the repositories.
type Card struct {
	Repo   *Repo
	Number int
}

// Ref is the card's name, the same as its branch (shop-29).
func (card Card) Ref() string { return card.Branch() }

// Branch is the card's branch.
func (card Card) Branch() string {
	return strings.Replace(card.Repo.Branch, "{n}", strconv.Itoa(card.Number), 1)
}

// Issue is owner/name#n.
func (card Card) Issue() string { return fmt.Sprintf("%s#%d", card.Repo.GitHub, card.Number) }

// ParseCard reads a card: its branch name (shop-29, agent-4) or, for the
// default repository, the bare number.
func (c *Config) ParseCard(ref string) (Card, error) {
	if number, err := strconv.Atoi(ref); err == nil && number > 0 {
		for i := range c.Repos {
			if c.Repos[i].Default {
				return Card{Repo: &c.Repos[i], Number: number}, nil
			}
		}
		return Card{}, fmt.Errorf("card %q: no default repository; use the branch name", ref)
	}
	for i := range c.Repos {
		prefix, suffix, _ := strings.Cut(c.Repos[i].Branch, "{n}")
		if !strings.HasPrefix(ref, prefix) || !strings.HasSuffix(ref, suffix) {
			continue
		}
		middle := strings.TrimSuffix(strings.TrimPrefix(ref, prefix), suffix)
		if number, err := strconv.Atoi(middle); err == nil && number > 0 {
			return Card{Repo: &c.Repos[i], Number: number}, nil
		}
	}
	var names []string
	for _, repo := range c.Repos {
		names = append(names, strings.Replace(repo.Branch, "{n}", "<n>", 1))
	}
	return Card{}, fmt.Errorf("unknown card %q; use %s", ref, strings.Join(names, ", "))
}

var placeholder = regexp.MustCompile(`\{([a-z]+)(?::([A-Za-z0-9_-]+))?\}`)

// Vars fills the {name} and {name:arg} placeholders of steps, files, env and
// show lines. Uppercase names are left alone, so shell ${VAR} survives.
type Vars struct {
	Simple map[string]string
	// Keyed by name, then by argument: {port:APP_PORT}, {worktree:agent}.
	Keyed map[string]map[string]string
}

// Expand replaces every placeholder, failing on an unknown one.
func (v Vars) Expand(text string) (string, error) {
	var missing []string
	result := placeholder.ReplaceAllStringFunc(text, func(match string) string {
		parts := placeholder.FindStringSubmatch(match)
		name, arg := parts[1], parts[2]
		if arg == "" {
			if value, ok := v.Simple[name]; ok {
				return value
			}
		} else if value, ok := v.Keyed[name][arg]; ok {
			return value
		}
		missing = append(missing, match)
		return match
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("unknown placeholder %s in %q", strings.Join(missing, ", "), text)
	}
	return result, nil
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}
