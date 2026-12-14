package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/pipeline"
)

// TestTheProviderChoosesTheExecutor runs the executor of each provider with
// a fake claude and a fake codex, which answer with their own names.
func TestTheProviderChoosesTheExecutor(t *testing.T) {
	dir := t.TempDir()
	script := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+content+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	claude := script("claude", `echo '{"result": "claude"}'`)
	codex := script("codex", `while [ $# -gt 0 ]; do
  if [ "$1" = "--output-last-message" ]; then echo codex > "$2"; fi
  shift
done`)
	for provider, want := range map[string]string{"": "claude", "claude": "claude", "codex": "codex"} {
		cfg, err := config.Load("../../testdata/shop")
		if err != nil {
			t.Fatal(err)
		}
		// Sem a chave, vale o padrão que Load já pôs.
		if provider != "" {
			cfg.Executor.Provider = provider
		}
		cfg.Claude.Command, cfg.Executor.Codex.Command = claude, codex
		cfg.Sandbox.Dir = filepath.Join(dir, "sandboxes")
		card, err := cfg.ParseCard("29")
		if err != nil {
			t.Fatal(err)
		}
		result, err := newRunner(cfg, card).Executor.Run(pipeline.AgentRun{Card: card, Stage: *cfg.Stage("spec"), Prompt: "p", Worktree: dir})
		if err != nil {
			t.Fatalf("provider %q: %v", provider, err)
		}
		if result.Text != want || filepath.Dir(result.Log) != filepath.Join(cfg.Sandbox.Dir, "logs") {
			t.Errorf("provider %q ran %+v, want %s", provider, result, want)
		}
	}
}
