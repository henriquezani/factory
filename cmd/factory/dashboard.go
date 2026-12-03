package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"syscall"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/dashboard"
	"github.com/henriquezani/factory/internal/registry"
	"github.com/henriquezani/factory/internal/sandbox"
)

// dashboardCommand serves the dashboard of every registered factory, plus
// the one -c, -f or the working directory points at when it is not
// registered.
func dashboardCommand(configFlag, factoryFlag string, args []string) error {
	listenFlag, port := "", 0
	for i := 0; i < len(args); i++ {
		if i+1 == len(args) {
			return fmt.Errorf("unknown argument %q; use --listen <host:port> or --port <n>", args[i])
		}
		switch args[i] {
		case "--listen":
			listenFlag = args[i+1]
		case "--port":
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				return fmt.Errorf("--port needs a number, got %q", args[i+1])
			}
			port = n
		default:
			return fmt.Errorf("unknown argument %q", args[i])
		}
		i++
	}
	reg, err := registry.Open()
	if err != nil {
		return err
	}
	addr, err := dashboard.Listen(listenFlag, port, reg.Dashboard.Listen, reg.Dashboard.Auth)
	if err != nil {
		return err
	}

	var factories []*dashboard.Factory
	add := func(name, path string, loadErr error) {
		for _, f := range factories {
			if f.Name == name {
				return
			}
		}
		if loadErr == nil {
			cfg, err := config.Load(path)
			if err == nil {
				factories = append(factories, &dashboard.Factory{Name: cfg.Name, Config: cfg, Board: board.New(cfg), Sandboxes: sandbox.New(cfg)})
				return
			}
			loadErr = err
		}
		factories = append(factories, &dashboard.Factory{Name: name, Error: loadErr.Error()})
	}
	if path, err := resolveConfig(configFlag, factoryFlag); err == nil {
		if cfg, err := config.Load(path); err == nil && !slices.Contains(reg.Names(), cfg.Name) {
			add(cfg.Name, path, nil)
		}
	}
	for _, entry := range reg.Factories {
		dir, err := reg.Resolve(entry, validate, warn)
		add(entry.Name, dir, err)
	}
	if len(factories) == 0 {
		return dashboard.ErrNoFactories
	}

	listener, err := net.Listen("tcp", addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("%s is taken by another program: pass --port <n>, or set dashboard.listen in %s", addr, reg.Path)
	}
	if err != nil {
		return err
	}
	server := &dashboard.Server{Factories: factories, Launcher: &dashboard.Processes{Registered: registered}, Addr: addr}
	fmt.Printf("Dashboard: http://%s (%d factories)\n", addr, len(factories))
	err = http.Serve(listener, server.Handler())
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	fmt.Fprintln(os.Stderr)
	return err
}
