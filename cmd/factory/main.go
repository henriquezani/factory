// Command factory drives the cards of a board to merge-ready pull requests,
// as described by factory.yaml.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	factory "github.com/henriquezani/factory"
	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/pipeline"
	"github.com/henriquezani/factory/internal/registry"
	"github.com/henriquezani/factory/internal/runs"
	"github.com/henriquezani/factory/internal/sandbox"
	"github.com/henriquezani/factory/internal/skills"
)

const usage = `Usage: factory [-f <factory> | -c <factory.yaml>] <command> [arguments]

  run <card> [--<option>] [--from <stage>] [--dry-run] [--accept-new-pipeline]
                                 take the card through the pipeline, resuming where it stopped
  pipeline show                  the factory's pipeline, with what it extends put together
  skills [<agent>]               the skills each agent gets, and where they come from
  board setup                    create the columns and labels (idempotent)
  board status <card>            print the card's column
  board move <card> <column>     move the card (key or name)
  board comment <card> <marker> [file]
                                 comment with <!-- factory:<marker> -->, body from file or stdin
  board comments <card> [--json] every comment in order, with its marker or "user"
  board label <card> add|remove <name>
  sandbox up <card> [--<option>] create or start the card's sandbox
  sandbox down <card> [--force]  remove it (the branch stays)
  sandbox list                   slots, cards and ports
  sandbox exec <card> <cmd...>   run a command with the sandbox's exec prefix
  sandbox run <card> '<shell>'   run a shell command in the card's worktree
  sandbox path <card>            print the card's worktree
  sandbox checks <card>          run the card's checks in its worktree: sandbox.checks (for the
                                 cards of sandbox.repo) and its repository's repos[].checks
  check                          validate the factory, and its ports against the other factories
  issue new --title <title> [--repo <key>] [--parent <card>] [--label <label>]... [--column <column>] [--dry-run]
                                 open an issue (body on stdin) with the factory's label, on the board
  pr review <card>               post a review comment (body on stdin) on the card's open pull requests

  factories list                 the registered factories and whether each is valid
  factories add <dir> | <git source> [--path <dir>] [--ref <ref>]
                                 register a definition: a local directory, or one in a repository
  factories remove <name>        unregister a factory
  factories sync [<name>]        fetch the definitions that come from repositories
  init [<dir>] [--project <n>]   write a new definition (.factory by default) for this repository
  watch [--once] [--dry-run] [--interval <30s|5m>] [--install]
                                 start the factories' automations by themselves; --install writes a systemd user unit
  dashboard [--listen <host:port>] [--port <n>]
                                 serve the dashboard of every registered factory on this machine
  schema                         print the JSON Schema of factory.yaml
  docs                           print the README: every command and every key of factory.yaml

A card is its branch name (shop-29, agent-4) or, for the default repository,
the issue number. The factory is -f (a registered name), -c (a factory.yaml or
its directory), $FACTORY_CONFIG, the .factory/ found from the current directory
upwards, or the only registered factory.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "factory:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	configFlag, factoryFlag := "", ""
	for len(args) >= 2 {
		switch args[0] {
		case "-c", "--config":
			configFlag, args = args[1], args[2:]
			continue
		case "-f", "--factory":
			factoryFlag, args = args[1], args[2:]
			continue
		}
		break
	}
	if len(args) == 0 || isHelp(args[0]) || (len(args) > 1 && isHelp(args[1])) {
		fmt.Print(usage)
		return nil
	}
	switch args[0] {
	case "factories":
		return factoriesCommand(args[1:])
	case "init":
		return initCommand(args[1:])
	case "dashboard":
		return dashboardCommand(configFlag, factoryFlag, args[1:])
	case "watch":
		return watchCommand(configFlag, factoryFlag, args[1:])
	case "docs":
		fmt.Print(factory.Docs)
		return nil
	case "schema":
		schema, err := config.Schema()
		if err != nil {
			return err
		}
		fmt.Println(string(schema))
		return nil
	}

	path, err := resolveConfig(configFlag, factoryFlag)
	if err != nil {
		return err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}

	switch args[0] {
	case "check":
		return checkCommand(cfg)
	case "board":
		return boardCommand(cfg, args[1:])
	case "sandbox":
		return sandboxCommand(cfg, args[1:])
	case "run":
		return runCommand(cfg, args[1:])
	case "skills":
		return skillsCommand(cfg, args[1:])
	case "issue":
		return issueCommand(cfg, args[1:])
	case "pr":
		return prCommand(cfg, args[1:])
	case "pipeline":
		if len(args) < 2 || args[1] != "show" {
			return errors.New("use factory pipeline show")
		}
		fmt.Print(cfg.Describe())
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}

func isHelp(arg string) bool { return arg == "help" || arg == "-h" || arg == "--help" }

func cardArg(cfg *config.Config, args []string) (config.Card, error) {
	if len(args) == 0 {
		return config.Card{}, errors.New("give the card")
	}
	return cfg.ParseCard(args[0])
}

func boardCommand(cfg *config.Config, args []string) error {
	b := board.New(cfg)
	if len(args) == 0 {
		return errors.New("board: give a command (setup, status, move, comment, comments, label)")
	}
	if args[0] == "setup" {
		report, err := b.Setup()
		for _, line := range report {
			fmt.Println(line)
		}
		return err
	}
	card, err := cardArg(cfg, args[1:])
	if err != nil {
		return err
	}
	rest := args[2:]
	switch args[0] {
	case "status":
		issue, err := b.Issue(card)
		if err != nil {
			return err
		}
		if issue.Item == "" {
			return fmt.Errorf("%s is not on the board", card.Issue())
		}
		fmt.Println(orNone(issue.Column))
	case "move":
		if len(rest) == 0 {
			return errors.New("give the column")
		}
		from, to, err := b.Move(card, rest[0])
		if err != nil {
			return err
		}
		fmt.Printf("%s: %s → %s\n", card.Issue(), orNone(from), to)
	case "comment":
		if len(rest) == 0 {
			return errors.New("give the marker")
		}
		var body []byte
		if len(rest) > 1 {
			body, err = os.ReadFile(rest[1])
		} else {
			if info, statErr := os.Stdin.Stat(); statErr == nil && info.Mode()&os.ModeCharDevice != 0 {
				return errors.New("give the body in a file or on stdin")
			}
			body, err = io.ReadAll(os.Stdin)
		}
		if err != nil {
			return err
		}
		url, err := b.Comment(card, rest[0], string(body))
		if err != nil {
			return err
		}
		fmt.Println(url)
	case "comments":
		comments, err := b.Comments(card)
		if err != nil {
			return err
		}
		if slices.Contains(rest, "--json") {
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(comments)
		}
		for _, c := range comments {
			fmt.Printf("=== %s · %s · %s\n%s\n\n", c.Stage, c.Author, c.CreatedAt, strings.TrimRight(c.Body, "\n"))
		}
	case "label":
		if len(rest) < 2 || (rest[0] != "add" && rest[0] != "remove") {
			return errors.New("use label <card> add|remove <name>")
		}
		if err := b.Label(card, rest[0] == "add", rest[1]); err != nil {
			return err
		}
		fmt.Printf("%s: %sed label %q\n", card.Issue(), strings.TrimSuffix(rest[0], "e"), rest[1])
	default:
		return fmt.Errorf("board: unknown command %q", args[0])
	}
	return nil
}

// splitOptions separates --<option> flags known to the sandbox from the
// other arguments.
func splitOptions(cfg *config.Config, args []string) (options, rest []string) {
	for _, arg := range args {
		if name, ok := strings.CutPrefix(arg, "--"); ok {
			if _, known := cfg.Sandbox.Options[name]; known {
				options = append(options, name)
				continue
			}
		}
		rest = append(rest, arg)
	}
	return options, rest
}

func sandboxCommand(cfg *config.Config, args []string) error {
	m := sandbox.New(cfg)
	m.Capacity = capacity(cfg)
	if len(args) == 0 {
		return errors.New("sandbox: give a command (up, down, list, exec, run, path)")
	}
	if args[0] == "list" {
		return m.List()
	}
	card, err := cardArg(cfg, args[1:])
	if err != nil {
		return err
	}
	rest := args[2:]
	switch args[0] {
	case "up":
		options, unknown := splitOptions(cfg, rest)
		if len(unknown) > 0 {
			return fmt.Errorf("unknown arguments %v; options: --%s", unknown, strings.Join(slices.Sorted(maps.Keys(cfg.Sandbox.Options)), ", --"))
		}
		return m.Up(card, options)
	case "down":
		return m.Down(card, slices.Contains(rest, "--force"))
	case "exec":
		return exitCode(m.Exec(card, rest))
	case "run":
		return exitCode(m.Run(card, strings.Join(rest, " ")))
	case "path":
		fmt.Println(m.Worktree(card))
		return nil
	case "checks":
		results, err := m.Checks(card)
		if err != nil {
			return err
		}
		failed := 0
		for _, result := range results {
			if !result.Passed {
				failed++
				fmt.Printf("\n%s failed (exit %d), last lines (all in %s):\n%s\n", result.Name, result.Code, result.Log, result.Tail)
			}
		}
		if failed > 0 {
			return fmt.Errorf("%d of %d checks failed", failed, len(results))
		}
		fmt.Printf("%d checks passed\n", len(results))
		return nil
	}
	return fmt.Errorf("sandbox: unknown command %q", args[0])
}

// exitCode passes a command's exit status through instead of an error line.
func exitCode(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		os.Exit(exitErr.ExitCode())
	}
	return err
}

func runCommand(cfg *config.Config, args []string) error {
	card, err := cardArg(cfg, args)
	if err != nil {
		return err
	}
	options, rest := splitOptions(cfg, args[1:])
	opts := pipeline.Options{SandboxOptions: options}
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--dry-run":
			opts.DryRun = true
		case "--accept-new-pipeline":
			opts.AcceptNewPipeline = true
		case "--from":
			if i+1 == len(rest) {
				return errors.New("--from needs a stage")
			}
			i++
			opts.From = rest[i]
		default:
			return fmt.Errorf("unknown argument %q", rest[i])
		}
	}

	return newRunner(cfg, card).Run(card, opts)
}

func notifier(cfg *config.Config) func(string, string) {
	return func(title, message string) {
		if cfg.Notify == "" {
			return
		}
		cmd := exec.Command("sh", "-c", cfg.Notify)
		cmd.Env = append(os.Environ(), "FACTORY_TITLE="+title, "FACTORY_MESSAGE="+message)
		_ = cmd.Run()
	}
}

func orNone(text string) string {
	if text == "" {
		return "(no column)"
	}
	return text
}

// tracker records the run in <sandbox.dir>/runs, where the dashboard sees
// what is running now.
func tracker(cfg *config.Config, card config.Card) func(config.Card, *config.Stage) {
	if cfg.Sandbox.Dir == "" {
		return nil
	}
	t := &runs.Tracker{Dir: runs.Dir(cfg.Sandbox.Dir), Branch: card.Branch()}
	return func(_ config.Card, stage *config.Stage) {
		var err error
		if stage == nil {
			err = t.Finish()
		} else {
			err = t.Stage(stage.Name, stage.Agent)
		}
		if err != nil {
			warn("recording the run for the dashboard: " + err.Error())
		}
	}
}

// waitingSandbox is the sandbox manager of factory run: when the machine
// has all the sandboxes it allows, it waits for one to go down.
func waitingSandbox(cfg *config.Config) *sandbox.Manager {
	m := sandbox.New(cfg)
	m.Capacity = capacity(cfg)
	m.Wait = true
	return m
}

// capacity counts the full sandboxes of every registered factory (and of
// this one) against maxSandboxes in the registry.
func capacity(cfg *config.Config) func() (int, int, error) {
	return func() (int, int, error) {
		reg, err := registry.Open()
		if err != nil {
			return 0, 0, err
		}
		if reg.MaxSandboxes == 0 {
			return 0, 0, nil
		}
		factories := []*config.Config{cfg}
		for _, entry := range reg.Factories {
			if entry.Name == cfg.Name {
				continue
			}
			dir, err := reg.Resolve(entry, validate, nil)
			if err != nil {
				continue
			}
			if other, err := config.Load(dir); err == nil {
				factories = append(factories, other)
			}
		}
		used := 0
		for _, f := range factories {
			if f.Sandbox.Repo == "" {
				continue
			}
			slots, err := sandbox.New(f).Slots()
			if err != nil {
				return 0, 0, err
			}
			used += len(slots)
		}
		return used, reg.MaxSandboxes, nil
	}
}

// skillsOf returns the skills of an agent of the factory, fetching those of
// other repositories into the skills cache.
func skillsOf(cfg *config.Config) func(string) ([]skills.Skill, error) {
	return func(agent string) ([]skills.Skill, error) {
		cache, err := skills.DefaultCache()
		if err != nil {
			return nil, err
		}
		return skills.For(cfg.Root, cache, agent)
	}
}

func skillsCommand(cfg *config.Config, args []string) error {
	agents, err := factory.Agents(cfg.Root)
	if err != nil {
		return err
	}
	names := slices.Sorted(maps.Keys(agents))
	if len(args) > 0 {
		if agents[args[0]] == nil {
			return fmt.Errorf("no agent named %q; the factory's agents: %s", args[0], strings.Join(names, ", "))
		}
		names = args[:1]
	}
	for _, agent := range names {
		list, err := skillsOf(cfg)(agent)
		if err != nil {
			return fmt.Errorf("%s: %w", agent, err)
		}
		fmt.Printf("%s:\n", agent)
		if len(list) == 0 {
			fmt.Println("  (no skills)")
		}
		for _, skill := range list {
			fmt.Printf("  %-28s %s\n  %-28s %s\n", skill.Name, skill.From, "", skill.Description)
		}
	}
	return nil
}

// newRunner is the runner of factory run, with everything a run needs: the
// board, the sandbox that waits for capacity, the provider's executor, the
// record of the live run for the dashboard and the agents' skills.
func newRunner(cfg *config.Config, card config.Card) *pipeline.Runner {
	runner := &pipeline.Runner{
		Config:    cfg,
		Board:     board.New(cfg),
		Sandbox:   waitingSandbox(cfg),
		Executor:  executorFor(cfg, filepath.Join(cfg.Sandbox.Dir, "logs")),
		Publisher: &pipeline.GitHub{Config: cfg},
		Notify:    notifier(cfg),
		Out:       os.Stdout,
		Track:     tracker(cfg, card),
		Skills:    skillsOf(cfg),
		Settle:    10 * time.Second,
		Sleep:     time.Sleep,
	}
	return runner
}

// executorFor is the executor of executor.provider, which Load has checked.
func executorFor(cfg *config.Config, logDir string) pipeline.Executor {
	if cfg.Executor.Provider == config.ProviderCodex {
		return pipeline.CodexAgent(cfg, logDir)
	}
	return pipeline.ClaudeAgent(cfg, logDir)
}

// readBody reads a body from stdin, refusing a terminal.
func readBody() (string, error) {
	if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		return "", errors.New("give the body on stdin")
	}
	body, err := io.ReadAll(os.Stdin)
	return string(body), err
}

// issueCommand opens an issue with the factory's label, puts it on the board
// and, with --parent, makes it a sub-issue of a card.
func issueCommand(cfg *config.Config, args []string) error {
	if len(args) == 0 || args[0] != "new" {
		return errors.New("use factory issue new --title <title> [--repo <key>] [--parent <card>] [--label <label>]... [--column <column>]")
	}
	var title, repoKey, parentRef, column string
	var labels []string
	dryRun := false
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		if rest[i] == "--dry-run" {
			dryRun = true
			continue
		}
		if i+1 == len(rest) {
			return fmt.Errorf("%s needs a value", rest[i])
		}
		value := rest[i+1]
		switch rest[i] {
		case "--title":
			title = value
		case "--repo":
			repoKey = value
		case "--parent":
			parentRef = value
		case "--label":
			labels = append(labels, value)
		case "--column":
			column = value
		default:
			return fmt.Errorf("unknown argument %q", rest[i])
		}
		i++
	}
	issue := board.NewIssue{Title: title, Repo: repoKey, Parent: parentRef, Labels: labels, Column: column}
	if dryRun {
		plan, err := board.PlanIssue(cfg, issue)
		if err != nil {
			return err
		}
		fmt.Print(describeIssuePlan(plan, title))
		return nil
	}
	if strings.TrimSpace(title) == "" {
		return errors.New("give --title")
	}
	body, err := readBody()
	if err != nil {
		return err
	}
	issue.Body = body
	created, err := board.OpenIssue(cfg, board.New(cfg), issue)
	if err != nil {
		return err
	}
	fmt.Printf("%s %s\n", created.Card.Ref(), created.URL)
	return nil
}

// describeIssuePlan says where factory issue new would open the issue.
func describeIssuePlan(plan board.IssuePlan, title string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "would open %q in %s (%s)\n", strings.TrimSpace(title), plan.Repo.GitHub, plan.Repo.Key)
	fmt.Fprintf(&b, "  labels: %s\n", strings.Join(plan.Labels, ", "))
	fmt.Fprintf(&b, "  column: %s\n", plan.Column)
	if plan.Parent != nil {
		fmt.Fprintf(&b, "  sub-issue of %s\n", plan.Parent.Ref())
	}
	return b.String()
}

// prCommand posts a review comment on the card's open pull requests.
func prCommand(cfg *config.Config, args []string) error {
	if len(args) < 2 || args[0] != "review" {
		return errors.New("use factory pr review <card> with the body on stdin")
	}
	card, err := cfg.ParseCard(args[1])
	if err != nil {
		return err
	}
	body, err := readBody()
	if err != nil {
		return err
	}
	posted, err := (&pipeline.GitHub{Config: cfg}).Review(card, body)
	if err != nil {
		return err
	}
	if posted == 0 {
		return fmt.Errorf("%s has no open pull request", card.Ref())
	}
	fmt.Printf("posted on %d pull request(s)\n", posted)
	return nil
}
