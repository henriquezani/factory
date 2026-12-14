package pipeline

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	"github.com/henriquezani/factory/internal/sandbox"
	"github.com/henriquezani/factory/internal/skills"
)

// Prompt is what an agent gets: the card, where to work, the factory's
// commands, the project's context and the stage's instructions. The agent's
// own file (agents/<name>.md) holds its role, the same for any project. With
// the codex provider the skills stay out: codexPrompt lists them by path.
func Prompt(cfg *config.Config, card config.Card, issue board.Issue, stage config.Stage, worktrees map[string]string, checks []sandbox.CheckResult, available []skills.Skill) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Card\n\n%s: issue %s, %q (%s).\n\n", card.Ref(), card.Issue(), issue.Title, issue.URL)

	b.WriteString("# Where to work\n\nEdit and commit only in these worktrees, with absolute paths; never in the main checkouts.\n\n")
	for _, key := range slices.Sorted(maps.Keys(worktrees)) {
		repo := cfg.Repo(key)
		fmt.Fprintf(&b, "- %s (%s): %s, branch %s, base %s\n", key, repo.GitHub, worktrees[key], card.Branch(), repo.Base)
	}

	fmt.Fprintf(&b, `
# Factory commands

The `+"`factory`"+` CLI is on PATH and already knows this factory.

- `+"`factory board comments %[1]s`"+`: every comment of the card in order, factory ones with their marker and the user's as "user". The user's comments win over everything before them.
- `+"`factory board comment %[1]s <marker>`"+` with the body on stdin: posts a marked comment. Markers: %[2]s.
- `+"`factory sandbox exec %[1]s <command>`"+`: runs a command in the card's sandbox.
- `+"`factory sandbox run %[1]s '<shell command>'`"+`: runs a shell command in the card's worktree.
- `+"`factory issue new --title <title> [--parent %[1]s] [--label <label>]`"+` with the body on stdin: opens an issue on the board with the factory's label; with --parent, as a sub-issue of this card. For splitting a card that is too big, or recording a follow-up that is out of this card's scope.
- `+"`factory pr review %[1]s`"+` with the body on stdin: posts a review comment on the card's open pull requests.

Never move the card, push, open a pull request or merge: the factory does that.
`, card.Ref(), strings.Join(cfg.Markers(), ", "))

	if context := strings.TrimSpace(cfg.Pipeline.Context); context != "" {
		fmt.Fprintf(&b, "\n# Project\n\n%s\n", context)
	}
	if instructions := strings.TrimSpace(stage.Instructions); instructions != "" {
		fmt.Fprintf(&b, "\n# This stage in this project\n\n%s\n", instructions)
	}
	if stage.RunsChecks() {
		b.WriteString(checksSection(checks))
	}
	if len(available) > 0 && cfg.Executor.Provider != config.ProviderCodex {
		fmt.Fprintf(&b, "\n# Skills of this factory\n\nUse them with the Skill tool when the work matches their description; the project's instructions above say when they apply.\n\n")
		for _, skill := range available {
			fmt.Fprintf(&b, "- `%s:%s`: %s\n", cfg.Claude.Plugin, skill.Name, skill.Description)
		}
	}
	if outputs := strings.TrimSpace(stage.Outputs); outputs != "" {
		fmt.Fprintf(&b, "\n# What your comment must contain\n\nThe next stages rely on it:\n\n%s\n", outputs)
	}

	results := slices.Sorted(maps.Keys(stage.Next))
	reasons := slices.Sorted(maps.Keys(cfg.Pipeline.NeedsYou.Labels))
	fmt.Fprintf(&b, "\n# Result\n\nYou are the %s stage. End your final message with one line `RESULT: <result>`, where the result is one of: %s; or `needs-you <reason>` (reason: %s) after posting the %s comment.\n",
		stage.Name, "`"+strings.Join(results, "`, `")+"`", strings.Join(reasons, ", "), cfg.Pipeline.NeedsYou.Marker)
	return b.String()
}

// ClaudeAgent runs a stage's agent with Claude Code in print mode, inside the
// card's worktree, and keeps its output in logDir. The stage's agent (a
// default or the definition's own) and its skills go into a plugin written
// for the session.
func ClaudeAgent(cfg *config.Config, logDir string) Executor {
	return ExecutorFunc(func(run AgentRun) (AgentResult, error) {
		started := time.Now()
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			return AgentResult{}, err
		}
		logPath := filepath.Join(logDir, fmt.Sprintf("%s-%s-%s.json", run.Card.Branch(), run.Stage.Name, started.Format("20060102-150405")))
		result := AgentResult{Log: logPath}

		pluginDir, err := os.MkdirTemp("", "factory-plugin-")
		if err != nil {
			return result, err
		}
		defer os.RemoveAll(pluginDir)
		agents, err := factory.Agents(cfg.Root)
		if err != nil {
			return result, err
		}
		// The session gets only its stage's agent, with the factory's model
		// for it, and only the skills that agent may use.
		agent := agents[run.Stage.Agent]
		if model := cfg.Agents[run.Stage.Agent].Model; model != "" {
			agent = factory.WithModel(agent, model)
		}
		skillDirs := map[string]string{}
		for _, skill := range run.Skills {
			skillDirs[skill.Name] = skill.Dir
		}
		if len(skillDirs) > 0 {
			agent = factory.WithTool(agent, "Skill")
		}
		if err := factory.WritePlugin(pluginDir, cfg.Claude.Plugin, map[string][]byte{run.Stage.Agent: agent}, skillDirs); err != nil {
			return result, err
		}

		args := slices.Clone(cfg.Claude.Args)
		args = append(args, "-p", run.Prompt,
			"--agent", cfg.Claude.Plugin+":"+run.Stage.Agent,
			"--plugin-dir", pluginDir,
			"--output-format", "json")
		args = append(args, addDirs(run)...)

		cmd := exec.Command(cfg.Claude.Command, args...)
		cmd.Dir = run.Worktree
		cmd.Env = sessionEnv(cfg)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		result.Elapsed = time.Since(started)
		os.WriteFile(logPath, stdout.Bytes(), 0o644)
		if stderr.Len() > 0 {
			os.WriteFile(strings.TrimSuffix(logPath, ".json")+".stderr", stderr.Bytes(), 0o644)
		}

		var output struct {
			Result  string  `json:"result"`
			IsError bool    `json:"is_error"`
			Subtype string  `json:"subtype"`
			Cost    float64 `json:"total_cost_usd"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
			if runErr == nil {
				runErr = err
			}
			return result, fmt.Errorf("%v\n%s", runErr, strings.TrimSpace(stderr.String()))
		}
		result.Text = output.Result
		result.Cost = output.Cost
		if output.IsError {
			return result, fmt.Errorf("claude ended with %s: %s", output.Subtype, output.Result)
		}
		if runErr != nil {
			return result, fmt.Errorf("%v\n%s", runErr, strings.TrimSpace(stderr.String()))
		}
		return result, nil
	})
}

// addDirs are the --add-dir flags of a session: the card's worktrees besides
// the one it runs in.
func addDirs(run AgentRun) []string {
	var args []string
	for _, key := range slices.Sorted(maps.Keys(run.Worktrees)) {
		if path := run.Worktrees[key]; path != run.Worktree {
			args = append(args, "--add-dir", path)
		}
	}
	return args
}

// sessionEnv is the environment of a session: this factory's definition and
// this binary first on PATH, for the factory commands of the prompt.
func sessionEnv(cfg *config.Config) []string {
	env := append(os.Environ(), "FACTORY_CONFIG="+cfg.Path)
	if self, err := os.Executable(); err == nil {
		env = append(env, "PATH="+filepath.Dir(self)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return env
}

// checksSection tells the agent what the factory's checks gave, so it
// reads the results instead of running the commands again.
func checksSection(checks []sandbox.CheckResult) string {
	var b strings.Builder
	b.WriteString("\n# Checks the factory ran\n\n")
	if len(checks) == 0 {
		b.WriteString("This card's repository declares no checks (sandbox.checks or repos[].checks): run what the stage asks yourself.\n")
		return b.String()
	}
	b.WriteString("The factory ran these in the card's sandbox just before this session. Do not run them again: read the results, and rerun a single test only to tell a flaky one from a real failure.\n\n| Check | Result | Time |\n|---|---|---|\n")
	for _, check := range checks {
		result := "✓ passed"
		switch {
		case check.TimedOut:
			result = "✗ stopped: took too long"
		case !check.Passed:
			result = fmt.Sprintf("✗ failed (exit %d)", check.Code)
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", check.Name, result, check.Duration)
	}
	for _, check := range checks {
		if check.Passed {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\nCommand: `%s`. Whole output: `%s`. Its last lines:\n\n```\n%s\n```\n", check.Name, check.Command, check.Log, check.Tail)
	}
	return b.String()
}
