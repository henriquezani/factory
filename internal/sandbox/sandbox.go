// Package sandbox gives a card an environment of its own: a git worktree on
// the card's branch plus whatever factory.yaml declares (env file, ports,
// copied paths, generated files and the steps that start and stop it).
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/henriquezani/factory/internal/config"
)

// Manager runs the sandboxes of one factory.
type Manager struct {
	cfg *config.Config
	// Out gets the output of the steps and of git.
	Out io.Writer
	// Capacity, when set, is asked before a new slot is taken: how many
	// full sandboxes the machine has and how many it allows (0: no limit).
	Capacity func() (used, limit int, err error)
	// Wait makes Up wait for capacity instead of refusing.
	Wait bool
	// Poll is how often a wait asks again (30s when zero).
	Poll time.Duration
}

// New returns the sandbox manager of the factory.
func New(cfg *config.Config) *Manager { return &Manager{cfg: cfg, Out: os.Stdout} }

// Slot is a taken sandbox slot.
type Slot struct {
	Number  int
	Branch  string
	Options []string
}

func (m *Manager) slotsDir() string { return filepath.Join(m.cfg.Sandbox.Dir, "slots") }

// Slots returns the taken slots by number.
func (m *Manager) Slots() (map[int]Slot, error) {
	slots := map[int]Slot{}
	for number := 1; number <= m.cfg.Sandbox.Slots; number++ {
		data, err := os.ReadFile(filepath.Join(m.slotsDir(), strconv.Itoa(number)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		fields := strings.Fields(string(data))
		if len(fields) == 0 {
			continue
		}
		slot := Slot{Number: number, Branch: fields[0]}
		// bin/sandbox wrote "<issue number> <0|1>": a card of the default
		// repository, without options.
		if legacy, err := m.cfg.ParseCard(fields[0]); err == nil && fields[0] == strconv.Itoa(legacy.Number) {
			slot.Branch = legacy.Branch()
		} else if len(fields) > 1 {
			slot.Options = strings.Split(fields[1], ",")
		}
		slots[number] = slot
	}
	return slots, nil
}

func (m *Manager) slotOf(card config.Card) (Slot, bool, error) {
	slots, err := m.Slots()
	if err != nil {
		return Slot{}, false, err
	}
	for _, slot := range slots {
		if slot.Branch == card.Branch() {
			return slot, true, nil
		}
	}
	return Slot{}, false, nil
}

// HasSlot says whether the card's repository runs in a slot (with ports and
// steps) rather than as a plain worktree.
func (m *Manager) HasSlot(card config.Card) bool {
	return m.cfg.Sandbox.Repo != "" && card.Repo.Key == m.cfg.Sandbox.Repo
}

// Worktree is where the card's branch is checked out.
func (m *Manager) Worktree(card config.Card) string {
	return filepath.Join(m.cfg.Sandbox.Dir, card.Branch())
}

func (m *Manager) optionWorktree(card config.Card, repoKey string) string {
	return filepath.Join(m.cfg.Sandbox.Dir, card.Branch()+"-"+repoKey)
}

// Worktrees returns every worktree of the card's sandbox: its own and those
// of its options, keyed by repository.
func (m *Manager) Worktrees(card config.Card) (map[string]string, error) {
	worktrees := map[string]string{card.Repo.Key: m.Worktree(card)}
	options, err := m.options(card)
	if err != nil {
		return worktrees, err
	}
	for _, name := range options {
		for _, key := range m.cfg.Sandbox.Options[name].Worktrees {
			worktrees[key] = m.optionWorktree(card, key)
		}
	}
	return worktrees, nil
}

// options are the card's sandbox options: its slot's, or those recorded
// when Prepare checked out its worktrees without a slot.
func (m *Manager) options(card config.Card) ([]string, error) {
	slot, found, err := m.slotOf(card)
	if err != nil {
		return nil, err
	}
	if found {
		return slot.Options, nil
	}
	data, err := os.ReadFile(m.optionsFile(card))
	if err != nil {
		return nil, nil
	}
	var options []string
	for _, name := range strings.Split(strings.TrimSpace(string(data)), ",") {
		if _, ok := m.cfg.Sandbox.Options[name]; ok {
			options = append(options, name)
		}
	}
	return options, nil
}

func (m *Manager) optionsFile(card config.Card) string {
	return filepath.Join(m.cfg.Sandbox.Dir, "worktrees", card.Branch())
}

// Level is how far the card's sandbox is up: "" (none), worktree or full.
func (m *Manager) Level(card config.Card) (string, error) {
	if _, found, err := m.slotOf(card); err != nil || found {
		return config.SandboxFull, err
	}
	if _, err := os.Stat(m.Worktree(card)); err == nil {
		return config.SandboxWorktree, nil
	}
	return "", nil
}

// Prepare checks out the card's worktrees (its own and those of the
// options) without a slot: for a stage that only reads and writes code. A
// card that already has its slot is left as it is.
func (m *Manager) Prepare(card config.Card, options []string) error {
	for _, name := range options {
		if _, ok := m.cfg.Sandbox.Options[name]; !ok {
			return fmt.Errorf("unknown option --%s", name)
		}
	}
	if !m.HasSlot(card) {
		return m.upWorktreeOnly(card)
	}
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, found, err := m.slotOf(card); err != nil || found {
		return err
	}
	recorded, _ := m.options(card)
	options = union(recorded, options)
	if err := m.ensureWorktrees(card, options); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.optionsFile(card)), 0o755); err != nil {
		return err
	}
	return os.WriteFile(m.optionsFile(card), []byte(strings.Join(options, ",")+"\n"), 0o644)
}

// ensureWorktrees checks out the worktrees the card and its options need
// that are not there yet.
func (m *Manager) ensureWorktrees(card config.Card, options []string) error {
	if err := os.MkdirAll(m.cfg.Sandbox.Dir, 0o755); err != nil {
		return err
	}
	wanted := map[string]string{card.Repo.Key: m.Worktree(card)}
	for _, name := range options {
		for _, key := range m.cfg.Sandbox.Options[name].Worktrees {
			wanted[key] = m.optionWorktree(card, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(wanted)) {
		if _, err := os.Stat(wanted[key]); err == nil {
			continue
		}
		if err := m.addWorktree(m.cfg.Repo(key), wanted[key], card.Branch()); err != nil {
			return err
		}
	}
	return nil
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, item := range b {
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}

// waitForCapacity holds a new slot back while the factory has every slot
// taken or the machine has as many full sandboxes as it allows: it waits
// when Wait is set, and refuses (or leaves the refusal to freeSlot)
// otherwise.
func (m *Manager) waitForCapacity(card config.Card) error {
	if m.Capacity == nil && !m.Wait {
		return nil
	}
	poll := m.Poll
	if poll == 0 {
		poll = 30 * time.Second
	}
	told := false
	for {
		// The factory's own slots: with Wait, a card waits for one instead
		// of failing on every slot taken.
		if m.Wait {
			slots, err := m.Slots()
			if err != nil {
				return err
			}
			if len(slots) >= m.cfg.Sandbox.Slots {
				if !told {
					fmt.Fprintf(m.Out, "Every slot of %s is taken; %s waits for one to go down…\n", m.cfg.Name, card.Ref())
					told = true
				}
				time.Sleep(poll)
				continue
			}
		}
		if m.Capacity == nil {
			return nil
		}
		used, limit, err := m.Capacity()
		if err != nil {
			return err
		}
		if limit == 0 || used < limit {
			return nil
		}
		if !m.Wait {
			return fmt.Errorf("this machine already has %d of the %d sandboxes it allows (maxSandboxes in the registry); take one down or wait", used, limit)
		}
		if !told {
			fmt.Fprintf(m.Out, "This machine already has %d of the %d sandboxes it allows; %s waits for one to go down…\n", used, limit, card.Ref())
			told = true
		}
		time.Sleep(poll)
	}
}

// Vars returns the placeholders of a card in a slot.
func (m *Manager) Vars(card config.Card, slot int, tty bool) (config.Vars, error) {
	ttyFlag := "-T"
	if tty {
		ttyFlag = ""
	}
	vars := config.Vars{
		Simple: map[string]string{
			"card":     strconv.Itoa(card.Number),
			"branch":   card.Branch(),
			"slot":     strconv.Itoa(slot),
			"dir":      m.cfg.Sandbox.Dir,
			"worktree": m.Worktree(card),
			"main":     card.Repo.Path,
			"tty":      ttyFlag,
		},
		Keyed: map[string]map[string]string{"port": {}, "worktree": {}},
	}
	for name, base := range m.cfg.Sandbox.Ports {
		vars.Keyed["port"][name] = strconv.Itoa(base + slot*m.cfg.Sandbox.PortStep)
	}
	for _, repo := range m.cfg.Repos {
		vars.Keyed["worktree"][repo.Key] = m.optionWorktree(card, repo.Key)
	}
	vars.Keyed["worktree"][card.Repo.Key] = m.Worktree(card)
	execPrefix, err := vars.Expand(m.cfg.Sandbox.Exec)
	if err != nil {
		return vars, err
	}
	vars.Simple["exec"] = strings.Join(strings.Fields(execPrefix), " ")
	return vars, nil
}

func (m *Manager) lock() (func(), error) {
	if err := os.MkdirAll(m.slotsDir(), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(m.cfg.Sandbox.Dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

// Up creates the card's sandbox, or starts it when it already exists.
func (m *Manager) Up(card config.Card, options []string) error {
	for _, name := range options {
		if _, ok := m.cfg.Sandbox.Options[name]; !ok {
			return fmt.Errorf("unknown option --%s", name)
		}
	}
	if !m.HasSlot(card) {
		return m.upWorktreeOnly(card)
	}
	if _, found, err := m.slotOf(card); err != nil {
		return err
	} else if !found {
		if err := m.waitForCapacity(card); err != nil {
			return err
		}
	}

	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()

	slot, found, err := m.slotOf(card)
	if err != nil {
		return err
	}
	if found {
		fmt.Fprintf(m.Out, "Card %s already has slot %d; starting it.\n", card.Ref(), slot.Number)
		vars, err := m.Vars(card, slot.Number, false)
		if err != nil {
			return err
		}
		steps := slices.Clone(m.cfg.Sandbox.Start)
		for _, name := range slot.Options {
			steps = append(steps, m.cfg.Sandbox.Options[name].Start...)
		}
		if err := m.runSteps(m.Worktree(card), vars, steps, false, time.Duration(m.cfg.Sandbox.UpTimeout)); err != nil {
			return err
		}
		return m.print(card, slot)
	}

	number, err := m.freeSlot()
	if err != nil {
		return err
	}
	vars, err := m.Vars(card, number, false)
	if err != nil {
		return err
	}
	if err := m.ensurePortsFree(vars); err != nil {
		return err
	}
	dir := m.Worktree(card)
	prepared, _ := os.ReadFile(m.optionsFile(card))
	if _, err := os.Stat(dir); err == nil && prepared == nil {
		return fmt.Errorf("%s already exists without a slot; remove it or run factory sandbox down %s", dir, card.Ref())
	}
	// A card whose worktrees a worktree-only stage checked out keeps them,
	// and the options it was given.
	recorded, _ := m.options(card)
	options = union(recorded, options)

	fmt.Fprintf(m.Out, "Card %s → slot %d\n", card.Ref(), number)
	if err := m.ensureWorktrees(card, options); err != nil {
		return err
	}
	slot = Slot{Number: number, Branch: card.Branch(), Options: options}
	content := slot.Branch
	if len(options) > 0 {
		content += " " + strings.Join(options, ",")
	}
	if err := os.WriteFile(filepath.Join(m.slotsDir(), strconv.Itoa(number)), []byte(content+"\n"), 0o644); err != nil {
		return err
	}
	os.Remove(m.optionsFile(card))
	unlock()
	unlock = nil

	if err := m.writeEnv(card, vars, options); err != nil {
		return err
	}
	for _, file := range m.cfg.Sandbox.Files {
		path, err := vars.Expand(file.Path)
		if err != nil {
			return err
		}
		content, err := vars.Expand(file.Content)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	if len(m.cfg.Sandbox.Copy) > 0 {
		fmt.Fprintf(m.Out, "Copying %s…\n", strings.Join(m.cfg.Sandbox.Copy, " and "))
		args := []string{"-a", "--reflink=auto"}
		for _, path := range m.cfg.Sandbox.Copy {
			args = append(args, filepath.Join(card.Repo.Path, path))
		}
		if err := m.run(dir, nil, "cp", append(args, dir+"/")...); err != nil {
			return err
		}
	}
	steps := slices.Clone(m.cfg.Sandbox.Up)
	for _, name := range options {
		steps = append(steps, m.cfg.Sandbox.Options[name].Up...)
	}
	if err := m.runSteps(dir, vars, steps, false, time.Duration(m.cfg.Sandbox.UpTimeout)); err != nil {
		return err
	}
	return m.print(card, slot)
}

func (m *Manager) upWorktreeOnly(card config.Card) error {
	dir := m.Worktree(card)
	if _, err := os.Stat(dir); err == nil {
		fmt.Fprintf(m.Out, "%s is at %s\n", card.Ref(), dir)
		return nil
	}
	if err := os.MkdirAll(m.cfg.Sandbox.Dir, 0o755); err != nil {
		return err
	}
	if err := m.addWorktree(card.Repo, dir, card.Branch()); err != nil {
		return err
	}
	fmt.Fprintf(m.Out, "%s checked out at %s (no slot: only a worktree)\n", card.Ref(), dir)
	return nil
}

func (m *Manager) freeSlot() (int, error) {
	slots, err := m.Slots()
	if err != nil {
		return 0, err
	}
	for number := 1; number <= m.cfg.Sandbox.Slots; number++ {
		if _, taken := slots[number]; !taken {
			return number, nil
		}
	}
	var taken []string
	for number := 1; number <= m.cfg.Sandbox.Slots; number++ {
		taken = append(taken, fmt.Sprintf("slot %d: %s", number, slots[number].Branch))
	}
	return 0, fmt.Errorf("every slot is taken (%s); free one with factory sandbox down <card>", strings.Join(taken, "; "))
}

func (m *Manager) ensurePortsFree(vars config.Vars) error {
	var busy []string
	for _, name := range slices.Sorted(maps.Keys(vars.Keyed["port"])) {
		port := vars.Keyed["port"][name]
		listener, err := net.Listen("tcp", ":"+port)
		if err != nil {
			busy = append(busy, port)
			continue
		}
		listener.Close()
	}
	if len(busy) > 0 {
		return fmt.Errorf("ports already in use: %s", strings.Join(busy, " "))
	}
	return nil
}

// addWorktree checks out the branch at dir: the local branch, the remote
// one, or a new branch from the freshest base.
func (m *Manager) addWorktree(repo *config.Repo, dir, branch string) error {
	if _, err := os.Stat(filepath.Join(repo.Path, ".git")); err != nil {
		return fmt.Errorf("%s not found at %s", repo.GitHub, repo.Path)
	}
	git := func(args ...string) error {
		return m.run(repo.Path, nil, "git", append([]string{"-C", repo.Path}, args...)...)
	}
	if git("show-ref", "--verify", "--quiet", "refs/heads/"+branch) == nil {
		if path := checkedOutAt(repo.Path, branch); path != "" {
			return fmt.Errorf("the branch %s is checked out at %s: switch that checkout to another branch (git switch %s) and run again", branch, path, repo.Base)
		}
		return git("worktree", "add", "--quiet", dir, branch)
	}
	base := repo.Base
	if git("fetch", "--quiet", "origin") == nil {
		if git("show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branch) == nil {
			return git("worktree", "add", "--quiet", "--track", "-b", branch, dir, "origin/"+branch)
		}
		base = "origin/" + repo.Base
	}
	return git("worktree", "add", "--quiet", "--no-track", "-b", branch, dir, base)
}

// checkedOutAt devolve o caminho do worktree do repositório que está com a
// branch em checkout, ou "" se nenhum estiver (ou se o git não responder: a
// conferência só melhora a mensagem, e o git worktree add segue decidindo).
func checkedOutAt(repoPath, branch string) string {
	out, err := exec.Command("git", "-C", repoPath, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return ""
	}
	var path string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if rest, ok := strings.CutPrefix(line, "worktree "); ok {
			path = rest
		} else if line == "branch refs/heads/"+branch {
			return path
		}
	}
	return ""
}

func (m *Manager) writeEnv(card config.Card, vars config.Vars, options []string) error {
	if m.cfg.Sandbox.EnvFile == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(card.Repo.Path, m.cfg.Sandbox.EnvFile))
	if err != nil {
		return err
	}
	values := map[string]string{}
	maps.Copy(values, vars.Keyed["port"])
	for key, value := range m.cfg.Sandbox.Env {
		if values[key], err = vars.Expand(value); err != nil {
			return err
		}
	}
	for _, name := range options {
		for key, value := range m.cfg.Sandbox.Options[name].Env {
			if values[key], err = vars.Expand(value); err != nil {
				return err
			}
		}
	}
	return os.WriteFile(filepath.Join(m.Worktree(card), m.cfg.Sandbox.EnvFile), []byte(SetEnv(string(data), values)), 0o600)
}

// SetEnv replaces or appends KEY=value lines in a dotenv file, keeping the
// rest as it is.
func SetEnv(content string, values map[string]string) string {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	done := map[string]bool{}
	for i, line := range lines {
		key, _, found := strings.Cut(line, "=")
		if value, ok := values[key]; found && ok {
			lines[i] = key + "=" + value
			done[key] = true
		}
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if !done[key] {
			lines = append(lines, key+"="+values[key])
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// Down removes the sandbox: its steps, worktrees, files and slot. The branch
// stays.
func (m *Manager) Down(card config.Card, force bool) error {
	slot, found, err := m.slotOf(card)
	if err != nil {
		return err
	}
	dir := m.Worktree(card)
	worktrees, err := m.Worktrees(card)
	if err != nil {
		return err
	}
	_, statErr := os.Stat(dir)
	if !found && statErr != nil {
		return fmt.Errorf("card %s has no sandbox", card.Ref())
	}
	if !force {
		if err := m.CheckClean(card); err != nil {
			return err
		}
	}

	if found {
		vars, err := m.Vars(card, slot.Number, false)
		if err != nil {
			return err
		}
		if statErr == nil {
			steps := slices.Clone(m.cfg.Sandbox.Down)
			for _, name := range slot.Options {
				steps = append(steps, m.cfg.Sandbox.Options[name].Down...)
			}
			// A step that fails here must not keep the rest from being removed.
			_ = m.runSteps(dir, vars, steps, true, 0)
		}
		for _, file := range m.cfg.Sandbox.Files {
			if path, err := vars.Expand(file.Path); err == nil {
				os.Remove(path)
			}
		}
	}
	for key, path := range worktrees {
		if _, err := os.Stat(path); err == nil {
			repo := m.cfg.Repo(key)
			if err := m.run(repo.Path, nil, "git", "-C", repo.Path, "worktree", "remove", "--force", path); err != nil {
				return err
			}
		}
	}
	if found {
		os.Remove(filepath.Join(m.slotsDir(), strconv.Itoa(slot.Number)))
	}
	os.Remove(m.optionsFile(card))
	fmt.Fprintf(m.Out, "Sandbox of %s removed; branch %s kept.\n", card.Ref(), card.Branch())
	return nil
}

// Dirty lists the worktrees of the card's sandbox that have uncommitted
// changes.
func (m *Manager) Dirty(card config.Card) ([]string, error) {
	worktrees, err := m.Worktrees(card)
	if err != nil {
		return nil, err
	}
	var dirty []string
	for _, key := range slices.Sorted(maps.Keys(worktrees)) {
		if uncommitted(worktrees[key]) > 0 {
			dirty = append(dirty, worktrees[key])
		}
	}
	return dirty, nil
}

// CheckClean refuses a sandbox with uncommitted changes, the way down
// without --force does.
func (m *Manager) CheckClean(card config.Card) error {
	dirty, err := m.Dirty(card)
	if err != nil {
		return err
	}
	if len(dirty) > 0 {
		return fmt.Errorf("%s has uncommitted changes; commit them or run factory sandbox down %s --force", dirty[0], card.Ref())
	}
	return nil
}

// uncommitted counts the lines of git status --porcelain, 0 when the path is
// not a worktree.
func uncommitted(path string) int {
	out, err := exec.Command("git", "-C", path, "status", "--porcelain").Output()
	if err != nil {
		return 0
	}
	text := strings.TrimRight(string(out), "\n")
	if text == "" {
		return 0
	}
	return len(strings.Split(text, "\n"))
}

// StatusTimeout bounds each sandbox.status command, so a stopped Docker
// does not hold up whoever asked.
var StatusTimeout = 10 * time.Second

// WorktreeInfo is one worktree of a sandbox.
type WorktreeInfo struct {
	Repo  string `json:"repo"`
	Path  string `json:"path"`
	Ahead int    `json:"ahead"`
	Dirty int    `json:"dirty"`
}

// Info is what a taken slot holds, for people.
type Info struct {
	Slot      int            `json:"slot"`
	Card      string         `json:"card"`
	Branch    string         `json:"branch"`
	Options   []string       `json:"options"`
	Path      string         `json:"path"`
	Show      []string       `json:"show"`
	Status    []string       `json:"status"`
	Worktrees []WorktreeInfo `json:"worktrees"`
}

// Info describes the card's sandbox: its slot, the show lines expanded, the
// output of the sandbox.status commands, and each worktree's commits ahead
// of its base and uncommitted files.
func (m *Manager) Info(card config.Card) (Info, error) {
	slot, found, err := m.slotOf(card)
	if err != nil {
		return Info{}, err
	}
	if !found {
		return Info{}, fmt.Errorf("card %s has no sandbox", card.Ref())
	}
	vars, err := m.Vars(card, slot.Number, false)
	if err != nil {
		return Info{}, err
	}
	info := Info{Slot: slot.Number, Card: card.Ref(), Branch: card.Branch(), Options: slot.Options, Path: m.Worktree(card)}
	if info.Options == nil {
		info.Options = []string{}
	}
	show, status := slices.Clone(m.cfg.Sandbox.Show), slices.Clone(m.cfg.Sandbox.Status)
	for _, name := range slot.Options {
		show = append(show, m.cfg.Sandbox.Options[name].Show...)
	}
	for _, line := range show {
		text, err := vars.Expand(line)
		if err != nil {
			return Info{}, err
		}
		info.Show = append(info.Show, text)
	}
	for _, step := range status {
		command, err := vars.Expand(step)
		if err != nil {
			return Info{}, err
		}
		info.Status = append(info.Status, runStatus(info.Path, command)...)
	}
	worktrees, err := m.Worktrees(card)
	if err != nil {
		return Info{}, err
	}
	for _, key := range slices.Sorted(maps.Keys(worktrees)) {
		path := worktrees[key]
		info.Worktrees = append(info.Worktrees, WorktreeInfo{Repo: key, Path: path, Ahead: ahead(path, m.cfg.Repo(key).Base), Dirty: uncommitted(path)})
	}
	return info, nil
}

// runStatus runs one status command and returns its output lines, with a
// last line saying why it failed.
func runStatus(dir, command string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), StatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if ctx.Err() != nil {
		return append(lines, fmt.Sprintf("(failed: %q took more than %s)", command, StatusTimeout))
	}
	if err != nil {
		return append(lines, fmt.Sprintf("(failed: %v)", err))
	}
	return lines
}

// ahead counts the commits of a worktree that its base does not have,
// against origin/<base> when the remote branch exists.
func ahead(path, base string) int {
	for _, ref := range []string{"origin/" + base, base} {
		out, err := exec.Command("git", "-C", path, "rev-list", "--count", ref+"..HEAD").Output()
		if err == nil {
			n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
			return n
		}
	}
	return 0
}

// List prints every slot.
func (m *Manager) List() error {
	slots, err := m.Slots()
	if err != nil {
		return err
	}
	for number := 1; number <= m.cfg.Sandbox.Slots; number++ {
		slot, taken := slots[number]
		if !taken {
			fmt.Fprintf(m.Out, "slot %d: free\n", number)
			continue
		}
		card, err := m.cfg.ParseCard(slot.Branch)
		if err != nil {
			fmt.Fprintf(m.Out, "slot %d: %s (%v)\n", number, slot.Branch, err)
			continue
		}
		if err := m.print(card, slot); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) print(card config.Card, slot Slot) error {
	vars, err := m.Vars(card, slot.Number, false)
	if err != nil {
		return err
	}
	options := ""
	if len(slot.Options) > 0 {
		options = " (--" + strings.Join(slot.Options, ", --") + ")"
	}
	fmt.Fprintf(m.Out, "slot %d: %s%s\n  path      %s\n", slot.Number, card.Ref(), options, m.Worktree(card))
	lines := slices.Clone(m.cfg.Sandbox.Show)
	for _, name := range slot.Options {
		lines = append(lines, m.cfg.Sandbox.Options[name].Show...)
	}
	for _, line := range lines {
		text, err := vars.Expand(line)
		if err != nil {
			return err
		}
		fmt.Fprintf(m.Out, "  %s\n", text)
	}
	return nil
}

// Exec runs a command with the sandbox's exec prefix in its worktree.
func (m *Manager) Exec(card config.Card, args []string) error {
	if len(args) == 0 {
		return errors.New("give the command to run")
	}
	slot, found, err := m.slotOf(card)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("card %s has no sandbox", card.Ref())
	}
	vars, err := m.Vars(card, slot.Number, isTerminal(os.Stdin) && isTerminal(os.Stdout))
	if err != nil {
		return err
	}
	shellArgs := append([]string{"-c", vars.Simple["exec"] + ` "$@"`, "factory"}, args...)
	return m.run(m.Worktree(card), os.Stdin, "sh", shellArgs...)
}

// Run runs a shell command in the card's worktree (docker compose ps, …).
func (m *Manager) Run(card config.Card, command string) error {
	dir := m.Worktree(card)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("card %s has no sandbox", card.Ref())
	}
	return m.run(dir, os.Stdin, "sh", "-c", command)
}

// runSteps runs shell steps in dir. With a timeout, a step that takes
// longer is stopped. A failed step's error ends with the last lines it
// printed, so whoever reads it sees why.
func (m *Manager) runSteps(dir string, vars config.Vars, steps []string, keepGoing bool, timeout time.Duration) error {
	var failed error
	for _, step := range steps {
		command, err := vars.Expand(step)
		if err != nil {
			return err
		}
		fmt.Fprintf(m.Out, "$ %s\n", command)
		ctx, cancel := context.Background(), context.CancelFunc(func() {})
		if timeout > 0 {
			ctx, cancel = context.WithTimeout(ctx, timeout)
		}
		tail := &tailWriter{max: 30}
		cmd := exec.CommandContext(ctx, "sh", "-c", command)
		cmd.Dir = dir
		cmd.Stdout = io.MultiWriter(m.Out, tail)
		cmd.Stderr = io.MultiWriter(m.Out, tail)
		cmd.WaitDelay = 5 * time.Second
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		err = cmd.Run()
		timedOut := ctx.Err() == context.DeadlineExceeded
		cancel()
		if err != nil {
			if timedOut {
				err = fmt.Errorf("took more than %s and was stopped", timeout)
			}
			stepErr := fmt.Errorf("step %q: %w", command, err)
			if lines := tail.String(); lines != "" {
				stepErr = fmt.Errorf("%w\n\nLast lines:\n%s", stepErr, lines)
			}
			if !keepGoing {
				return stepErr
			}
			fmt.Fprintf(m.Out, "  (failed: %v)\n", err)
			failed = stepErr
		}
	}
	return failed
}

// tailWriter keeps the last lines written to it.
type tailWriter struct {
	max   int
	lines []string
	part  string
}

func (t *tailWriter) Write(p []byte) (int, error) {
	text := t.part + string(p)
	parts := strings.Split(text, "\n")
	t.part = parts[len(parts)-1]
	for _, line := range parts[:len(parts)-1] {
		t.lines = append(t.lines, line)
	}
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
	return len(p), nil
}

func (t *tailWriter) String() string {
	lines := t.lines
	if t.part != "" {
		lines = append(slices.Clone(lines), t.part)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (m *Manager) run(dir string, stdin io.Reader, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.Stdout = m.Out
	cmd.Stderr = m.Out
	if m.Out == os.Stdout {
		cmd.Stderr = os.Stderr
	}
	return cmd.Run()
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
