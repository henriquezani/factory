package sandbox

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/henriquezani/factory/internal/config"
)

// CheckResult is how one of the card's checks went.
type CheckResult struct {
	Name     string        `json:"name"`
	Command  string        `json:"command"`
	Passed   bool          `json:"passed"`
	Code     int           `json:"code"`
	TimedOut bool          `json:"timedOut"`
	Duration time.Duration `json:"duration"`
	// Tail is the last lines of the output; Log has all of it.
	Tail string `json:"tail"`
	Log  string `json:"log"`
}

// checkTail is how many lines of a check's output its result keeps.
const checkTail = 80

// Checks runs the card's checks (config.ChecksOf: sandbox.checks and those
// of the card's options for the cards of sandbox.repo, then the
// repository's own repos[].checks) in the card's worktree, every one of
// them even after a failure. The output of each goes to
// <sandbox.dir>/logs/<branch>-check-<name>-<time>.log.
func (m *Manager) Checks(card config.Card) ([]CheckResult, error) {
	slot := 0
	if m.HasSlot(card) {
		found, ok, err := m.slotOf(card)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("the checks need the sandbox of %s up: give the stage sandbox: full", card.Ref())
		}
		slot = found.Number
	}
	vars, err := m.Vars(card, slot, false)
	if err != nil {
		return nil, err
	}
	options, err := m.options(card)
	if err != nil {
		return nil, err
	}
	checks := m.cfg.ChecksOf(card, options)
	if len(checks) == 0 {
		return nil, nil
	}

	logs := filepath.Join(m.cfg.Sandbox.Dir, "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return nil, err
	}
	var results []CheckResult
	for _, check := range checks {
		command, err := vars.Expand(check.Run)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(m.Out, "  check %s: %s\n", check.Name, command)
		result := CheckResult{Name: check.Name, Command: command,
			Log: filepath.Join(logs, fmt.Sprintf("%s-check-%s-%s.log", card.Branch(), safeName(check.Name), time.Now().Format("20060102-150405")))}
		m.runCheck(m.Worktree(card), command, time.Duration(check.Timeout), &result)
		results = append(results, result)
	}
	return results, nil
}

func (m *Manager) runCheck(dir, command string, timeout time.Duration, result *CheckResult) {
	started := time.Now()
	log, err := os.Create(result.Log)
	if err != nil {
		result.Tail, result.Code = err.Error(), -1
		return
	}
	defer log.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	tail := &tailWriter{max: checkTail}
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Stdout = io.MultiWriter(log, tail)
	cmd.Stderr = io.MultiWriter(log, tail)
	cmd.WaitDelay = 5 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	err = cmd.Run()
	result.Duration = time.Since(started).Round(time.Second)
	result.Tail = tail.String()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		result.TimedOut, result.Code = true, -1
	case err == nil:
		result.Passed = true
	default:
		result.Code = -1
		if exit, ok := err.(*exec.ExitError); ok {
			result.Code = exit.ExitCode()
		}
	}
	state := "passed"
	if !result.Passed {
		state = fmt.Sprintf("failed (exit %d)", result.Code)
		if result.TimedOut {
			state = fmt.Sprintf("stopped after %s", timeout)
		}
	}
	fmt.Fprintf(m.Out, "    %s in %s\n", state, result.Duration)
}

func safeName(name string) string {
	out := []rune{}
	for _, r := range name {
		if r == '/' || r == ' ' || r == '\\' {
			r = '_'
		}
		out = append(out, r)
	}
	return string(out)
}
