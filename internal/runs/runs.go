// Package runs records the factory runs that are alive: while factory run
// works on a card, <sandbox.dir>/runs/<branch>.json says which stage and
// agent it is on and since when. The file goes away when the run ends; one
// whose process is gone is stale and is removed when read.
package runs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Run is one live factory run.
type Run struct {
	Branch         string    `json:"branch"`
	Stage          string    `json:"stage"`
	Agent          string    `json:"agent"`
	PID            int       `json:"pid"`
	StartedAt      time.Time `json:"startedAt"`
	StageStartedAt time.Time `json:"stageStartedAt"`
}

// Dir is where a factory records its live runs, inside its sandbox.dir.
func Dir(sandboxDir string) string { return filepath.Join(sandboxDir, "runs") }

func path(dir, branch string) string { return filepath.Join(dir, branch+".json") }

// Write records the run, replacing what was there for its branch.
func Write(dir string, run Run) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return err
	}
	temp := path(dir, run.Branch) + ".tmp"
	if err := os.WriteFile(temp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(temp, path(dir, run.Branch))
}

// Finish removes the branch's record.
func Finish(dir, branch string) error {
	err := os.Remove(path(dir, branch))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Tracker records one run as it moves through its stages.
type Tracker struct {
	Dir    string
	Branch string
	// Now is the clock; time.Now when nil.
	Now     func() time.Time
	started time.Time
}

// Stage records that the run entered a stage with the agent.
func (t *Tracker) Stage(stage, agent string) error {
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	at := now()
	if t.started.IsZero() {
		t.started = at
	}
	return Write(t.Dir, Run{Branch: t.Branch, Stage: stage, Agent: agent, PID: os.Getpid(), StartedAt: t.started, StageStartedAt: at})
}

// Finish removes the run's record.
func (t *Tracker) Finish() error { return Finish(t.Dir, t.Branch) }

// List returns the live runs, by branch. A record whose process is gone is
// removed.
func List(dir string) ([]Run, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []Run
	for _, entry := range entries {
		branch, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var run Run
		if json.Unmarshal(data, &run) != nil || !Alive(run.PID) {
			Finish(dir, branch)
			continue
		}
		runs = append(runs, run)
	}
	slices.SortFunc(runs, func(a, b Run) int { return strings.Compare(a.Branch, b.Branch) })
	return runs, nil
}

// Find returns the branch's live run.
func Find(dir, branch string) (Run, bool) {
	all, err := List(dir)
	if err != nil {
		return Run{}, false
	}
	for _, run := range all {
		if run.Branch == branch {
			return run, true
		}
	}
	return Run{}, false
}

// Alive says whether a process with the pid exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
