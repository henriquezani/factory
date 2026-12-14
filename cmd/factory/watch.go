package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/launch"
	"github.com/henriquezani/factory/internal/pipeline"
	"github.com/henriquezani/factory/internal/registry"
	"github.com/henriquezani/factory/internal/sandbox"
	"github.com/henriquezani/factory/internal/watch"
)

// machineFactories loads every registered factory, plus the one -c, -f or
// the working directory points at when it is not registered. A factory that
// does not load comes with its error.
func machineFactories(configFlag, factoryFlag string) ([]*config.Config, []error) {
	reg, err := registry.Open()
	if err != nil {
		return nil, []error{err}
	}
	var factories []*config.Config
	var problems []error
	if path, err := resolveConfig(configFlag, factoryFlag); err == nil {
		if cfg, err := config.Load(path); err == nil && !slices.Contains(reg.Names(), cfg.Name) {
			factories = append(factories, cfg)
		}
	}
	for _, entry := range reg.Factories {
		dir, err := reg.Resolve(entry, validate, warn)
		if err != nil {
			problems = append(problems, fmt.Errorf("factory %s: %w", entry.Name, err))
			continue
		}
		cfg, err := config.Load(dir)
		if err != nil {
			problems = append(problems, fmt.Errorf("factory %s: %w", entry.Name, err))
			continue
		}
		factories = append(factories, cfg)
	}
	return factories, problems
}

// registered says whether a factory is in the registry now, for the
// processes the dashboard and the watch start.
func registered(name string) bool {
	reg, err := registry.Open()
	return err == nil && reg.Find(name) != nil
}

func watchCommand(configFlag, factoryFlag string, args []string) error {
	once, install, dryRun, interval := false, false, false, ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--once":
			once = true
		case "--install":
			install = true
		case "--dry-run":
			dryRun, once = true, true
		case "--interval":
			if i+1 == len(args) {
				return errors.New("--interval needs a duration, like 60s or 5m")
			}
			interval = args[i+1]
			i++
		default:
			return fmt.Errorf("unknown argument %q", args[i])
		}
	}
	if install {
		return installWatch()
	}
	reg, err := registry.Open()
	if err != nil {
		return err
	}
	if interval == "" {
		interval = reg.Watch.Interval
	}
	every := time.Minute
	if interval != "" {
		if every, err = time.ParseDuration(interval); err != nil || every < 10*time.Second {
			return fmt.Errorf("the interval %q must be a duration of 10s or more", interval)
		}
	}

	var current []*config.Config
	w := &watch.Watcher{
		Load: func() ([]*watch.Factory, error) {
			configs, problems := machineFactories(configFlag, factoryFlag)
			current = configs
			var factories []*watch.Factory
			for _, cfg := range configs {
				factories = append(factories, &watch.Factory{Config: cfg, Board: board.New(cfg), PRs: &pipeline.GitHub{Config: cfg}, Sandboxes: sandbox.New(cfg)})
			}
			return factories, errors.Join(problems...)
		},
		Launcher: &launch.Processes{Dir: "watch", Registered: registered},
		Capacity: func() (int, int, error) {
			reg, err := registry.Open()
			if err != nil || reg.MaxSandboxes == 0 {
				return 0, 0, err
			}
			used := 0
			for _, cfg := range current {
				if cfg.Sandbox.Repo == "" {
					continue
				}
				slots, err := sandbox.New(cfg).Slots()
				if err != nil {
					return 0, 0, err
				}
				used += len(slots)
			}
			return used, reg.MaxSandboxes, nil
		},
		Notify: func(cfg *config.Config, title, message string) { notifier(cfg)(title, message) },
		Out:    os.Stdout,
		DryRun: dryRun,
	}
	if once {
		w.Tick()
		return nil
	}
	fmt.Printf("Watching the factories every %s (Ctrl+C stops; the runs it started go on).\n", every)
	stop := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		close(stop)
	}()
	w.Run(every, stop)
	return nil
}

// installWatch writes a systemd user unit that keeps factory watch running.
func installWatch() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "systemd", "user", "factory-watch.service")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	unit := fmt.Sprintf(`[Unit]
Description=factory watch: the software factories' automations
After=network-online.target

[Service]
ExecStart=%s watch
Restart=on-failure
RestartSec=30
# gh, git, docker and claude (or codex) must be on this PATH.
Environment=PATH=%s

[Install]
WantedBy=default.target
`, self, os.Getenv("PATH"))
	if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
		return err
	}
	fmt.Printf("Wrote %s.\n\nTo start it now and at every login:\n  systemctl --user daemon-reload\n  systemctl --user enable --now factory-watch\n\nIts output: journalctl --user -u factory-watch -f\n", path)
	return nil
}
