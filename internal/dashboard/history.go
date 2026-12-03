package dashboard

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/pipeline"
)

// Session is one agent session of a card, read from its log.
type Session struct {
	Stage      string    `json:"stage"`
	StartedAt  time.Time `json:"startedAt"`
	DurationMs int64     `json:"durationMs"`
	CostUsd    float64   `json:"costUsd"`
	// Result is the session's RESULT, or "erro" when the log is not valid,
	// the session failed or it ended without a RESULT.
	Result string `json:"result"`
	Log    string `json:"log"`
	Stderr string `json:"stderr,omitempty"`
}

// History is every session of a card, oldest first, with the totals.
type History struct {
	Sessions        []Session `json:"sessions"`
	TotalCostUsd    float64   `json:"totalCostUsd"`
	TotalDurationMs int64     `json:"totalDurationMs"`
}

// ResultError is the result of a session that has none to show.
const ResultError = "erro"

const logTime = "20060102-150405"

// ReadHistory reads the logs of the branch in <sandbox.dir>/logs, named
// <branch>-<stage>-<YYYYMMDD-HHMMSS>.json by the factory's executor.
func ReadHistory(cfg *config.Config, branch string) (History, error) {
	history := History{Sessions: []Session{}}
	dir := filepath.Join(cfg.Sandbox.Dir, "logs")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return history, nil
	}
	if err != nil {
		return history, err
	}
	for _, entry := range entries {
		stage, started, ok := parseLogName(cfg, branch, entry.Name())
		if !ok {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		session := Session{Stage: stage, StartedAt: started, Log: path, Result: ResultError}
		if stderr := strings.TrimSuffix(path, ".json") + ".stderr"; exists(stderr) {
			session.Stderr = stderr
		}
		var log struct {
			Result     string  `json:"result"`
			IsError    bool    `json:"is_error"`
			DurationMs int64   `json:"duration_ms"`
			Cost       float64 `json:"total_cost_usd"`
		}
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &log) == nil {
			session.DurationMs, session.CostUsd = log.DurationMs, log.Cost
			if result, found := pipeline.ParseResult(log.Result); found && !log.IsError {
				session.Result = result
			}
		}
		history.Sessions = append(history.Sessions, session)
		history.TotalCostUsd += session.CostUsd
		history.TotalDurationMs += session.DurationMs
	}
	slices.SortStableFunc(history.Sessions, func(a, b Session) int { return a.StartedAt.Compare(b.StartedAt) })
	return history, nil
}

// parseLogName reads <branch>-<stage>-<YYYYMMDD-HHMMSS>.json, with the stage
// one of the pipeline's, so shop-4 does not take the logs of shop-44.
func parseLogName(cfg *config.Config, branch, name string) (string, time.Time, bool) {
	rest, ok := strings.CutPrefix(name, branch+"-")
	if !ok {
		return "", time.Time{}, false
	}
	rest, ok = strings.CutSuffix(rest, ".json")
	if !ok || len(rest) < len(logTime)+2 {
		return "", time.Time{}, false
	}
	stage, stamp := rest[:len(rest)-len(logTime)-1], rest[len(rest)-len(logTime):]
	if rest[len(stage)] != '-' || cfg.Stage(stage) == nil {
		return "", time.Time{}, false
	}
	started, err := time.ParseInLocation(logTime, stamp, time.Local)
	if err != nil {
		return "", time.Time{}, false
	}
	return stage, started, true
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// CostSince sums the cost of the factory's agent sessions whose logs started
// at or after since.
func CostSince(cfg *config.Config, since time.Time) float64 {
	dir := filepath.Join(cfg.Sandbox.Dir, "logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	total := 0.0
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || len(name) < len(logTime) {
			continue
		}
		started, err := time.ParseInLocation(logTime, name[len(name)-len(logTime):], time.Local)
		if err != nil || started.Before(since) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var log struct {
			Cost float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal(data, &log) == nil {
			total += log.Cost
		}
	}
	return total
}
