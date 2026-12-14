package pipeline

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	factory "github.com/henriquezani/factory"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/skills"
)

// codexPrompt is a stage's prompt for codex exec, which has no agents or
// plugins: the body of the stage's agent and its skills, each with the path
// of its SKILL.md, come before what Prompt says.
func codexPrompt(cfg *config.Config, agent, prompt string, available []skills.Skill) (string, error) {
	agents, err := factory.Agents(cfg.Root)
	if err != nil {
		return "", err
	}
	// O papel pode citar a ferramenta Skill e os nomes do plugin, que só
	// existem no Claude Code.
	terms := []string{"with the Skill tool", "by reading their `SKILL.md`", "the Skill tool", "the skill's `SKILL.md`"}
	for _, skill := range available {
		terms = append(terms, "`"+cfg.Claude.Plugin+":"+skill.Name+"`", "`"+skill.Name+"`")
	}
	role := strings.NewReplacer(terms...).Replace(factory.Body(agents[agent]))

	var b strings.Builder
	fmt.Fprintf(&b, "# Your role\n\n%s\n\n", strings.TrimSpace(role))
	if len(available) > 0 {
		b.WriteString("# Skills of this factory\n\nEach one is a file of instructions. Read it when the work matches its description, before doing that work; the project's instructions below say when they apply. Its supporting files are next to it.\n\n")
		for _, skill := range available {
			fmt.Fprintf(&b, "- `%s` (`%s`): %s\n", skill.Name, filepath.Join(skill.Dir, "SKILL.md"), skill.Description)
		}
		b.WriteString("\n")
	}
	b.WriteString(prompt)
	return b.String(), nil
}

// CodexAgent runs a stage's agent with codex exec, inside the card's
// worktree, and keeps its events and stderr in logDir. The stage's agent and
// its skills go in the prompt. Codex does not say what a session cost, so
// the result's Cost is always 0.
func CodexAgent(cfg *config.Config, logDir string) Executor {
	return ExecutorFunc(func(run AgentRun) (AgentResult, error) {
		started := time.Now()
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			return AgentResult{}, err
		}
		logPath := filepath.Join(logDir, fmt.Sprintf("%s-%s-%s.jsonl", run.Card.Branch(), run.Stage.Name, started.Format("20060102-150405")))
		result := AgentResult{Log: logPath}

		sessionDir, err := os.MkdirTemp("", "factory-codex-")
		if err != nil {
			return result, err
		}
		defer os.RemoveAll(sessionDir)
		// The session reads copies of its skills, as the plugin's are.
		available := slices.Clone(run.Skills)
		for i, skill := range available {
			available[i].Dir = filepath.Join(sessionDir, "skills", skill.Name)
			if err := os.CopyFS(available[i].Dir, os.DirFS(skill.Dir)); err != nil {
				return result, fmt.Errorf("skill %s: %w", skill.Name, err)
			}
		}
		prompt, err := codexPrompt(cfg, run.Stage.Agent, run.Prompt, available)
		if err != nil {
			return result, err
		}

		codex := cfg.Executor.Codex
		lastMessage := filepath.Join(sessionDir, "last-message")
		args := append([]string{"exec"}, codex.Args...)
		args = append(args, "--cd", run.Worktree)
		args = append(args, addDirs(run)...)
		args = append(args, "--json", "--output-last-message", lastMessage)
		model := codex.Model
		if model == "" {
			model = cfg.Agents[run.Stage.Agent].Model
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args, "-")

		cmd := exec.Command(codex.Command, args...)
		cmd.Dir = run.Worktree
		cmd.Env = sessionEnv(cfg)
		cmd.Stdin = strings.NewReader(prompt)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		result.Elapsed = time.Since(started)
		if err := os.WriteFile(logPath, stdout.Bytes(), 0o644); err != nil && runErr == nil {
			return result, err
		}
		if stderr.Len() > 0 {
			os.WriteFile(strings.TrimSuffix(logPath, ".jsonl")+".stderr", stderr.Bytes(), 0o644)
		}

		// Codex reports some failures only as events, on stdout.
		details := tail(stderr.String())
		if details == "" {
			details = tail(stdout.String())
		}
		var exit *exec.ExitError
		switch {
		case errors.As(runErr, &exit) && exit.ExitCode() >= 0:
			return result, fmt.Errorf("%s exec ended with exit code %d\n%s", codex.Command, exit.ExitCode(), details)
		case runErr != nil:
			return result, fmt.Errorf("%s exec: %w\n%s", codex.Command, runErr, details)
		}
		text, err := os.ReadFile(lastMessage)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return result, err
		}
		if result.Text = strings.TrimSpace(string(text)); result.Text == "" {
			return result, fmt.Errorf("%s exec ended with exit code 0 but left no final message\n%s", codex.Command, details)
		}
		return result, nil
	})
}

// tail is the end of a command's output: its last 20 lines, 2000 bytes at
// most, so the runner's own cut keeps what comes before it in an error.
func tail(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	text := strings.Join(lines[max(0, len(lines)-20):], "\n")
	if len(text) > 2000 {
		text = "…" + strings.ToValidUTF8(text[len(text)-2000:], "")
	}
	return text
}
