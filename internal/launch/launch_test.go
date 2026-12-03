package launch

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/henriquezani/factory/internal/config"
)

func TestProcessesRunTheActionDetached(t *testing.T) {
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sandbox.Dir = t.TempDir()
	processes := &Processes{Dir: "watch", Argv: func(*config.Config, []string) ([]string, error) {
		return []string{"sh", "-c", `echo oi; echo "$FACTORY_CONFIG"; exit 2`}, nil
	}}
	job, err := processes.Launch(cfg, "shop-44", "run", []string{"run", "shop-44"})
	if err != nil {
		t.Fatal(err)
	}
	if !processes.Busy("shop", "shop-44") && job.State != "running" {
		t.Fatal("a fresh job is not running")
	}
	deadline := time.Now().Add(5 * time.Second)
	for processes.Busy("shop", "shop-44") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	done, ok := processes.Job(job.ID)
	if !ok || done.State != "failed" || done.Code != 2 || !strings.Contains(done.Output, "oi\n"+cfg.Path) || done.Command != "factory run shop-44" {
		t.Fatalf("job %+v", done)
	}
	if filepath.Dir(done.Log) != filepath.Join(cfg.Sandbox.Dir, "watch") {
		t.Fatalf("log in %s", done.Log)
	}
	if jobs := processes.Jobs(); len(jobs) != 1 || jobs[0].Output != "" {
		t.Fatalf("the list must not carry the output: %+v", jobs)
	}
}

// A registered factory is started by name: the path its owner loaded may be
// of a definition the registry has replaced since.
func TestARegisteredFactoryStartsByName(t *testing.T) {
	cfg := &config.Config{Name: "shop", Path: "/cache/abc/.factory/factory.yaml"}
	p := &Processes{}
	if got := p.factoryFlag(cfg); strings.Join(got, " ") != "-c /cache/abc/.factory/factory.yaml" {
		t.Fatalf("without a registry: %v", got)
	}
	p.Registered = func(name string) bool { return name == "shop" }
	if got := p.factoryFlag(cfg); strings.Join(got, " ") != "-f shop" {
		t.Fatalf("registered: %v", got)
	}
	argv, err := p.defaultArgv(cfg, []string{"run", "shop-44"})
	if err != nil || strings.Join(argv[1:], " ") != "-f shop run shop-44" {
		t.Fatalf("argv %v %v", argv, err)
	}
}
