package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/registry"
)

// validate is what a definition from a repository must pass before the
// registry starts using it.
func validate(dir string) error {
	_, err := config.Load(dir)
	return err
}

func warn(message string) { fmt.Fprintln(os.Stderr, "factory: warning:", message) }

// resolveConfig picks the factory.yaml a command works on: -c, -f, the one
// in $FACTORY_CONFIG (set for the agents of a run, so they see the same
// definition), the .factory/ found from the working directory upwards, or
// the only registered factory.
func resolveConfig(configFlag, factoryFlag string) (string, error) {
	if configFlag != "" {
		path := config.FactoryFile(configFlag)
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("-c %s: %w", configFlag, err)
		}
		return path, nil
	}
	if factoryFlag != "" {
		reg, err := registry.Open()
		if err != nil {
			return "", err
		}
		entry := reg.Find(factoryFlag)
		if entry == nil {
			return "", fmt.Errorf("no factory named %q; registered: %s", factoryFlag, orNoneList(reg.Names()))
		}
		dir, err := reg.Resolve(*entry, validate, warn)
		if err != nil {
			return "", err
		}
		return config.FactoryFile(dir), nil
	}
	if env := os.Getenv("FACTORY_CONFIG"); env != "" {
		return config.FactoryFile(env), nil
	}
	if cwd, err := os.Getwd(); err == nil {
		if path, ok := config.Discover(cwd); ok {
			return path, nil
		}
	}
	reg, err := registry.Open()
	if err != nil {
		return "", err
	}
	if len(reg.Factories) == 1 {
		dir, err := reg.Resolve(reg.Factories[0], validate, warn)
		if err != nil {
			return "", err
		}
		return config.FactoryFile(dir), nil
	}
	if len(reg.Factories) == 0 {
		return "", errors.New("no factory here: run inside a repository with a .factory/ directory, pass -c <factory.yaml>, or register one with factory factories add <dir>")
	}
	return "", fmt.Errorf("no factory here and %d are registered (%s): pass -f <name> or run inside a repository with a .factory/ directory", len(reg.Factories), strings.Join(reg.Names(), ", "))
}

// checkCommand validates the factory (Load already did) and checks that its
// sandboxes do not take the ports of another registered factory.
func checkCommand(cfg *config.Config) error {
	fmt.Printf("%s: %s is valid: %d repositories, %d stages\n", cfg.Name, cfg.Path, len(cfg.Repos), len(cfg.Pipeline.Stages))
	fmt.Print(describeFactory(cfg))
	reg, err := registry.Open()
	if err != nil {
		return err
	}
	factories := []*config.Config{cfg}
	for _, entry := range reg.Factories {
		if entry.Name == cfg.Name {
			continue
		}
		dir, err := reg.Resolve(entry, validate, warn)
		if err != nil {
			warn(fmt.Sprintf("factory %s: %v; its ports were not compared", entry.Name, err))
			continue
		}
		other, err := config.Load(dir)
		if err != nil {
			warn(fmt.Sprintf("factory %s: %v; its ports were not compared", entry.Name, err))
			continue
		}
		factories = append(factories, other)
	}
	clashes := config.PortClashes(factories)
	if len(clashes) > 0 {
		return fmt.Errorf("ports taken by two factories (change ports or portStep in one of them):\n  %s", strings.Join(clashes, "\n  "))
	}
	if len(factories) > 1 {
		fmt.Printf("no port clashes with the %d other registered factories\n", len(factories)-1)
	}
	return nil
}

// describeFactory lists what a card is made of: the repositories (by key),
// the columns and the labels, for /factory:new and whoever opens a card.
func describeFactory(cfg *config.Config) string {
	var b strings.Builder
	for _, repo := range cfg.Repos {
		def := ""
		if repo.Default {
			def = ", default"
		}
		fmt.Fprintf(&b, "  repo %s: %s (branch %s%s)\n", repo.Key, repo.GitHub, repo.Branch, def)
	}
	var columns, labels []string
	for _, column := range cfg.Board.Columns {
		columns = append(columns, column.Key)
	}
	for _, label := range cfg.Board.Labels {
		labels = append(labels, label.Name)
	}
	fmt.Fprintf(&b, "  columns: %s\n", strings.Join(columns, ", "))
	if len(labels) > 0 {
		fmt.Fprintf(&b, "  labels: %s\n", strings.Join(labels, ", "))
	}
	return b.String()
}

func factoriesCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("factories: give a command (list, add, remove, sync)")
	}
	reg, err := registry.Open()
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		if len(reg.Factories) == 0 {
			fmt.Printf("No factories registered in %s; add one with factory factories add <dir>.\n", reg.Path)
			return nil
		}
		for _, entry := range reg.Factories {
			status := "ok"
			dir, err := reg.Resolve(entry, validate, warn)
			if err == nil {
				var cfg *config.Config
				if cfg, err = config.Load(dir); err == nil {
					status = fmt.Sprintf("ok: %d repositories, %d stages", len(cfg.Repos), len(cfg.Pipeline.Stages))
				}
			}
			if err != nil {
				status = "invalid: " + err.Error()
			}
			fmt.Printf("%-16s %s\n%-16s %s\n", entry.Name, entry.Where(), "", status)
		}
		return nil
	case "add":
		entry, err := newEntry(reg, args[1:])
		if err != nil {
			return err
		}
		if err := reg.Add(entry); err != nil {
			return err
		}
		if err := reg.Save(); err != nil {
			return err
		}
		fmt.Printf("Registered %s (%s) in %s\n", entry.Name, entry.Where(), reg.Path)
		return nil
	case "remove":
		if len(args) < 2 {
			return errors.New("give the factory's name")
		}
		if err := reg.Remove(args[1]); err != nil {
			return err
		}
		if err := reg.Save(); err != nil {
			return err
		}
		fmt.Printf("Removed %s from %s\n", args[1], reg.Path)
		return nil
	case "sync":
		failed := false
		for _, entry := range reg.Factories {
			if !entry.Remote() || (len(args) > 1 && entry.Name != args[1]) {
				continue
			}
			changed, err := reg.Sync(entry, validate)
			switch {
			case err != nil:
				failed = true
				fmt.Printf("%s: %v\n", entry.Name, err)
			case changed:
				fmt.Printf("%s: updated to the latest %s\n", entry.Name, orDefault(entry.Ref, "default branch"))
			default:
				fmt.Printf("%s: up to date\n", entry.Name)
			}
		}
		if failed {
			return errors.New("some definitions did not sync")
		}
		return nil
	}
	return fmt.Errorf("factories: unknown command %q", args[0])
}

// newEntry reads the arguments of factories add. A path that exists is a
// local definition (the directory with factory.yaml, or a repository with
// .factory/); anything else is a git source.
func newEntry(reg *registry.Registry, args []string) (registry.Entry, error) {
	var where, path, ref string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--path", "--ref":
			if i+1 == len(args) {
				return registry.Entry{}, fmt.Errorf("%s needs a value", args[i])
			}
			if args[i] == "--path" {
				path = args[i+1]
			} else {
				ref = args[i+1]
			}
			i++
		default:
			if where != "" {
				return registry.Entry{}, fmt.Errorf("unknown argument %q", args[i])
			}
			where = args[i]
		}
	}
	if where == "" {
		return registry.Entry{}, errors.New("give the definition's directory or its repository (github.com/owner/repo)")
	}

	if _, err := os.Stat(where); err == nil {
		if path != "" || ref != "" {
			return registry.Entry{}, errors.New("--path and --ref are for definitions in a repository")
		}
		dir, err := filepath.Abs(where)
		if err != nil {
			return registry.Entry{}, err
		}
		if filepath.Base(dir) == "factory.yaml" {
			dir = filepath.Dir(dir)
		} else if _, err := os.Stat(filepath.Join(dir, "factory.yaml")); err != nil {
			dir = filepath.Join(dir, config.DefinitionDir)
		}
		cfg, err := config.Load(dir)
		if err != nil {
			return registry.Entry{}, err
		}
		return registry.Entry{Name: cfg.Name, Path: dir}, nil
	}

	entry := registry.Entry{Source: where, Path: orDefault(path, config.DefinitionDir), Ref: ref}
	if _, err := reg.Sync(entry, validate); err != nil {
		return registry.Entry{}, err
	}
	cfg, err := config.Load(reg.Dir(entry))
	if err != nil {
		return registry.Entry{}, err
	}
	entry.Name = cfg.Name
	return entry, nil
}

var githubRemote = regexp.MustCompile(`github\.com[:/]([^/]+)/([^/]+?)(\.git)?$`)

// initCommand writes a definition for the repository in the working
// directory: its GitHub remote, the default pipeline with the four default
// agents, and a sandbox that is only a worktree per card.
func initCommand(args []string) error {
	dir, project := config.DefinitionDir, 0
	for i := 0; i < len(args); i++ {
		if args[i] == "--project" && i+1 < len(args) {
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n <= 0 {
				return fmt.Errorf("--project needs the number of a GitHub project, got %q", args[i+1])
			}
			project = n
			i++
			continue
		}
		if strings.HasPrefix(args[i], "-") {
			return fmt.Errorf("unknown argument %q: use factory init [<dir>] [--project <n>]", args[i])
		}
		dir = args[i]
	}
	path := filepath.Join(dir, "factory.yaml")
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}

	top, err := output("git", "rev-parse", "--show-toplevel")
	if err != nil {
		return errors.New("run factory init inside the repository the factory works on")
	}
	remote, _ := output("git", "remote", "get-url", "origin")
	match := githubRemote.FindStringSubmatch(remote)
	if match == nil {
		return fmt.Errorf("the origin remote (%q) is not on GitHub", remote)
	}
	owner, repo := match[1], match[2]
	base := "master"
	if head, err := output("git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		base = strings.TrimPrefix(head, "origin/")
	}
	name := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(repo), "-"), "-")

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf(initTemplate, name, owner, project, name, owner, repo, top, base, name, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	fmt.Printf("Wrote %s for %s/%s.\n\nNext:\n", path, owner, repo)
	if project == 0 {
		fmt.Println("  - set board.project to the number of your GitHub project (or run init again with --project <n>)")
	}
	fmt.Printf("  - review the pipeline and the sandbox, then run factory check\n  - factory factories add %s\n  - factory board setup\n", dir)
	return nil
}

const initTemplate = `# A software factory: a card of the board goes through an analyst, a
# developer, a reviewer and a tester and comes out as a pull request for you
# to merge. Every key is in the README of factory.

schemaVersion: v1
name: %s

board:
    owner: %s
    project: %d
    columns:
        - { key: todo, name: Todo, color: GREEN, description: "Not started" }
        - { key: refinement, name: Refinement, color: BLUE, description: "The analyst is writing the specification" }
        - { key: in-progress, name: In Progress, color: YELLOW, description: "The developer is implementing it" }
        - { key: code-review, name: Code Review, color: GRAY, description: "The reviewer is checking the diff" }
        - { key: testing, name: Testing, color: YELLOW, description: "The tester is running the checks" }
        - { key: needs-you, name: Needs You, color: RED, description: "Waiting for you" }
        - { key: approved, name: Approved, color: ORANGE, description: "Pull request open, waiting for your merge" }
        - { key: done, name: Done, color: PURPLE, description: "Merged" }
    labels:
        - { name: "needs: decision", color: fbca04, description: "Waiting for a decision" }
        - { name: "needs: error", color: b60205, description: "Stopped on an error the factory could not fix" }

repos:
    - key: %s
      github: %s/%s
      path: %s
      base: %s
      branch: %s-{n}
      default: true

# No sandbox.repo: every card gets only a worktree in dir. Declare repo,
# ports, env and the up/down steps when the project needs services.
sandbox:
    dir: ~/factories/%s-sandboxes

# The default pipeline (analyst, developer, reviewer, tester): see it with
# factory pipeline show. Add instructions per stage, start rules, gates or
# stages of your own here; the README shows how.
pipeline:
    extends: default
    context: |
        What every agent must know about the project: the stack, where the
        rules are (CLAUDE.md), how to run the tests and the linters.
    needsYou:
        labels:
            decisão: "needs: decision"
            erro: "needs: error"
`

func output(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func orNoneList(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
