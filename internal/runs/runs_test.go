package runs

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTrackerWritesAndFinishes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runs")
	clock := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	tracker := &Tracker{Dir: dir, Branch: "shop-44", Now: func() time.Time { return clock }}

	if err := tracker.Stage("spec", "analyst"); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(5 * time.Minute)
	if err := tracker.Stage("implementation", "developer"); err != nil {
		t.Fatal(err)
	}
	var run Run
	data, err := os.ReadFile(filepath.Join(dir, "shop-44.json"))
	if err != nil || json.Unmarshal(data, &run) != nil {
		t.Fatalf("record: %s %v", data, err)
	}
	if run.Stage != "implementation" || run.Agent != "developer" || run.PID != os.Getpid() ||
		!run.StartedAt.Equal(clock.Add(-5*time.Minute)) || !run.StageStartedAt.Equal(clock) {
		t.Fatalf("got %+v", run)
	}

	live, err := List(dir)
	if err != nil || len(live) != 1 || live[0].Branch != "shop-44" {
		t.Fatalf("list %v %v", live, err)
	}
	if _, ok := Find(dir, "shop-44"); !ok {
		t.Fatal("find missed the live run")
	}
	if err := tracker.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "shop-44.json")); err == nil {
		t.Fatal("finish left the record")
	}
	if err := tracker.Finish(); err != nil {
		t.Fatalf("a second finish must not fail: %v", err)
	}
}

func TestStaleRecordsAreRemoved(t *testing.T) {
	dir := t.TempDir()
	done := exec.Command("true")
	if err := done.Run(); err != nil {
		t.Fatal(err)
	}
	Write(dir, Run{Branch: "shop-17", PID: done.Process.Pid})
	os.WriteFile(filepath.Join(dir, "shop-18.json"), []byte("not json"), 0o644)
	Write(dir, Run{Branch: "shop-19", PID: os.Getpid()})

	live, err := List(dir)
	if err != nil || len(live) != 1 || live[0].Branch != "shop-19" {
		t.Fatalf("list %v %v", live, err)
	}
	for _, branch := range []string{"shop-17", "shop-18"} {
		if _, err := os.Stat(filepath.Join(dir, branch+".json")); err == nil {
			t.Errorf("the stale record of %s was kept", branch)
		}
	}
	if runs, err := List(filepath.Join(dir, "missing")); err != nil || runs != nil {
		t.Fatalf("a missing directory has no runs: %v %v", runs, err)
	}
}
