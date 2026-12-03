// Package launch starts factory commands as processes of their own session,
// so they outlive whoever started them (the dashboard, factory watch), and
// keeps what it started in memory.
package launch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/henriquezani/factory/internal/config"
)

// Job is a factory command started for a card.
type Job struct {
	ID        string    `json:"id"`
	Factory   string    `json:"factory"`
	Card      string    `json:"card"`
	Action    string    `json:"action"`
	Command   string    `json:"command"`
	StartedAt time.Time `json:"startedAt"`
	// State is running, ok or failed.
	State string `json:"state"`
	Code  int    `json:"code"`
	Log   string `json:"log"`
	// Output is the log's content, only when one job is asked for.
	Output string `json:"output,omitempty"`
}

// Launcher starts actions and keeps them, in memory, for as long as its
// owner runs.
type Launcher interface {
	Launch(cfg *config.Config, card, action string, args []string) (Job, error)
	Jobs() []Job
	Job(id string) (Job, bool)
	Busy(factory, card string) bool
}

// Processes launches each action as a factory process of its own session
// (Setsid), so closing its owner does not stop a run. The output goes to
// <sandbox.dir>/<Dir>/<branch>-<action>-<time>.log.
type Processes struct {
	// Dir is the folder in sandbox.dir for the output: dashboard, watch.
	Dir string
	// Argv builds the command line of an action; by default this binary
	// with -f <name> for a registered factory, -c <factory.yaml> for another,
	// and the action's arguments.
	Argv func(cfg *config.Config, args []string) ([]string, error)
	// Registered says whether a factory is in the registry. Such a factory is
	// started by name, so the process takes the definition current then: the
	// path its owner loaded may be of a commit the registry has replaced.
	Registered func(name string) bool

	mu   sync.Mutex
	jobs []*Job
	next int
}

// factoryFlag picks the factory for the process: its name when registered,
// its file otherwise.
func (p *Processes) factoryFlag(cfg *config.Config) []string {
	if p.Registered != nil && p.Registered(cfg.Name) {
		return []string{"-f", cfg.Name}
	}
	return []string{"-c", cfg.Path}
}

func (p *Processes) defaultArgv(cfg *config.Config, args []string) ([]string, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return append(append([]string{self}, p.factoryFlag(cfg)...), args...), nil
}

// Launch starts the action.
func (p *Processes) Launch(cfg *config.Config, card, action string, args []string) (Job, error) {
	argv := p.Argv
	if argv == nil {
		argv = p.defaultArgv
	}
	command, err := argv(cfg, args)
	if err != nil {
		return Job{}, err
	}
	sub := p.Dir
	if sub == "" {
		sub = "dashboard"
	}
	dir := filepath.Join(cfg.Sandbox.Dir, sub)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Job{}, err
	}
	started := time.Now()
	logPath := filepath.Join(dir, fmt.Sprintf("%s-%s-%s.log", card, action, started.Format("20060102-150405")))
	logFile, err := os.Create(logPath)
	if err != nil {
		return Job{}, err
	}
	fmt.Fprintf(logFile, "$ factory %s\n", strings.Join(args, " "))

	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.Env = os.Environ()
	if flag := p.factoryFlag(cfg); flag[0] == "-c" {
		cmd.Env = append(cmd.Env, "FACTORY_CONFIG="+cfg.Path)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return Job{}, err
	}

	p.mu.Lock()
	p.next++
	job := &Job{ID: fmt.Sprint(p.next), Factory: cfg.Name, Card: card, Action: action,
		Command: "factory " + strings.Join(args, " "), StartedAt: started, State: "running", Log: logPath}
	p.jobs = append(p.jobs, job)
	p.mu.Unlock()

	go func() {
		err := cmd.Wait()
		logFile.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		job.State = "ok"
		if err != nil {
			job.State, job.Code = "failed", -1
			if exit, ok := err.(*exec.ExitError); ok {
				job.Code = exit.ExitCode()
			}
		}
	}()
	return *job, nil
}

// Jobs lists the actions, newest first, without their output.
func (p *Processes) Jobs() []Job {
	p.mu.Lock()
	defer p.mu.Unlock()
	jobs := []Job{}
	for _, job := range slices.Backward(p.jobs) {
		jobs = append(jobs, *job)
	}
	return jobs
}

// Job returns one action with its output.
func (p *Processes) Job(id string) (Job, bool) {
	p.mu.Lock()
	var found *Job
	for _, job := range p.jobs {
		if job.ID == id {
			copy := *job
			found = &copy
		}
	}
	p.mu.Unlock()
	if found == nil {
		return Job{}, false
	}
	if output, err := os.ReadFile(found.Log); err == nil {
		found.Output = string(output)
	}
	return *found, true
}

// Busy says whether the card has an action still running.
func (p *Processes) Busy(factory, card string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, job := range p.jobs {
		if job.Factory == factory && job.Card == card && job.State == "running" {
			return true
		}
	}
	return false
}
