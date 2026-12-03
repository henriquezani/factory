// Package registry keeps the list of a machine's factories in
// ~/.config/factory/factories.yaml. A factory is a definition directory:
// a local path, or a directory inside a git repository that the registry
// clones into ~/.cache/factory/definitions and keeps on its ref.
//
// The registry is configuration, not state: it only says where each
// definition is.
package registry

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/henriquezani/factory/internal/gitcache"
)

// Entry is one registered factory.
type Entry struct {
	// Name is the factory's name, from its factory.yaml.
	Name string `yaml:"name"`
	// Path is the definition directory: a local path, or with Source a
	// directory inside the repository (".factory" by default).
	Path string `yaml:"path"`
	// Source is a git repository: github.com/owner/repo, or any URL or path
	// git can clone.
	Source string `yaml:"source,omitempty"`
	// Ref is the branch, tag or full commit SHA the definition follows; the
	// repository's default branch when empty.
	Ref string `yaml:"ref,omitempty"`
}

// Remote says whether the definition comes from a git repository.
func (e Entry) Remote() bool { return e.Source != "" }

// Where describes the entry for people.
func (e Entry) Where() string {
	if !e.Remote() {
		return e.Path
	}
	where := e.Source + ":" + e.Path
	if e.Ref != "" {
		where += "@" + e.Ref
	}
	return where
}

// Dashboard is the machine's dashboard settings.
type Dashboard struct {
	// Listen is host:port; 127.0.0.1:7400 when empty.
	Listen string `yaml:"listen,omitempty"`
	// Auth is how people log in: only "none" so far, which keeps the
	// dashboard on the loopback address.
	Auth string `yaml:"auth,omitempty"`
}

// WatchSettings are the machine's factory watch settings.
type WatchSettings struct {
	// Interval is how often it looks at the boards (60s when empty).
	Interval string `yaml:"interval,omitempty"`
}

// Registry is the factories.yaml file and the cache of git definitions.
type Registry struct {
	Path      string  `yaml:"-"`
	Cache     string  `yaml:"-"`
	Factories []Entry `yaml:"factories"`
	// Dashboard is how factory dashboard listens on this machine.
	Dashboard Dashboard `yaml:"dashboard,omitempty"`
	// Watch is how factory watch runs on this machine.
	Watch WatchSettings `yaml:"watch,omitempty"`
	// MaxSandboxes limits the full sandboxes (with a slot) of all the
	// factories together on this machine; 0 is no limit.
	MaxSandboxes int `yaml:"maxSandboxes,omitempty"`
	// FetchEvery is how long a git definition goes without fetching when
	// a command resolves it.
	FetchEvery time.Duration `yaml:"-"`
}

// Open reads the registry: $FACTORY_REGISTRY, or factory/factories.yaml in
// the user's config directory. A missing file is an empty registry.
func Open() (*Registry, error) {
	path := os.Getenv("FACTORY_REGISTRY")
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(dir, "factory", "factories.yaml")
	}
	cache := os.Getenv("FACTORY_CACHE")
	if cache == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return nil, err
		}
		cache = filepath.Join(dir, "factory", "definitions")
	}
	return Load(path, cache)
}

// Load reads the registry at path, with git definitions cached in cache.
func Load(path, cache string) (*Registry, error) {
	r := &Registry{Path: path, Cache: cache, FetchEvery: 5 * time.Minute}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(r); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i := range r.Factories {
		if !r.Factories[i].Remote() {
			r.Factories[i].Path = expandHome(r.Factories[i].Path)
		}
	}
	return r, nil
}

// Save writes the registry.
func (r *Registry) Save() error {
	if err := os.MkdirAll(filepath.Dir(r.Path), 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(r)
	if err != nil {
		return err
	}
	header := "# The factories of this machine, written by factory factories add|remove.\n"
	return os.WriteFile(r.Path, append([]byte(header), data...), 0o644)
}

// Find returns the entry with the name, or nil.
func (r *Registry) Find(name string) *Entry {
	for i := range r.Factories {
		if r.Factories[i].Name == name {
			return &r.Factories[i]
		}
	}
	return nil
}

// Names lists the registered factories.
func (r *Registry) Names() []string {
	var names []string
	for _, entry := range r.Factories {
		names = append(names, entry.Name)
	}
	return names
}

// Add registers an entry, refusing a name that is already taken.
func (r *Registry) Add(entry Entry) error {
	if r.Find(entry.Name) != nil {
		return fmt.Errorf("a factory named %q is already registered; remove it first", entry.Name)
	}
	r.Factories = append(r.Factories, entry)
	return nil
}

// Remove unregisters a factory. Its cached clone stays until the cache is
// cleared.
func (r *Registry) Remove(name string) error {
	index := slices.IndexFunc(r.Factories, func(e Entry) bool { return e.Name == name })
	if index < 0 {
		return fmt.Errorf("no factory named %q; registered: %s", name, strings.Join(r.Names(), ", "))
	}
	r.Factories = slices.Delete(r.Factories, index, index+1)
	return nil
}

// Dir returns the entry's definition directory. A git definition that was
// never synced has none yet: Dir returns "".
func (r *Registry) Dir(entry Entry) string {
	if !entry.Remote() {
		return entry.Path
	}
	current, err := os.ReadFile(filepath.Join(r.repoDir(entry), "current"))
	if err != nil {
		return ""
	}
	return filepath.Join(r.repoDir(entry), strings.TrimSpace(string(current)), entry.Path)
}

// Resolve returns the entry's definition directory, syncing a git
// definition first when it was never synced or not fetched for FetchEvery.
// A failed fetch only warns while there is a valid definition to use.
func (r *Registry) Resolve(entry Entry, validate func(dir string) error, warn func(string)) (string, error) {
	if !entry.Remote() {
		return entry.Path, nil
	}
	dir := r.Dir(entry)
	fetched, err := os.Stat(filepath.Join(r.repoDir(entry), "fetched"))
	if dir != "" && err == nil && time.Since(fetched.ModTime()) < r.FetchEvery {
		return dir, nil
	}
	if _, err := r.Sync(entry, validate); err != nil {
		if dir == "" {
			return "", err
		}
		if warn != nil {
			warn(fmt.Sprintf("factory %s: %v; using the definition already synced", entry.Name, err))
		}
	}
	return r.Dir(entry), nil
}

// Sync fetches a git definition and moves it to the commit its ref points
// at, but only when the definition there passes validate: an invalid
// definition leaves the previous one in use. It says whether the commit
// changed.
func (r *Registry) Sync(entry Entry, validate func(dir string) error) (bool, error) {
	if !entry.Remote() {
		return false, nil
	}
	base := r.repoDir(entry)
	clone := filepath.Join(base, "repo")
	if _, err := os.Stat(clone); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(base, 0o755); err != nil {
			return false, err
		}
		if err := gitcache.Clone(entry.Source, clone); err != nil {
			return false, err
		}
	} else if err := gitcache.Fetch(clone); err != nil {
		return false, err
	}
	now := time.Now()
	if err := os.WriteFile(filepath.Join(base, "fetched"), []byte(now.Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return false, err
	}

	sha, err := gitcache.Resolve(clone, entry.Ref)
	if err != nil {
		return false, err
	}
	current := ""
	if data, err := os.ReadFile(filepath.Join(base, "current")); err == nil {
		current = strings.TrimSpace(string(data))
	}
	if sha == current {
		return false, nil
	}

	checkout := filepath.Join(base, sha)
	if _, err := os.Stat(checkout); errors.Is(err, fs.ErrNotExist) {
		if err := gitcache.Extract(clone, sha, checkout); err != nil {
			os.RemoveAll(checkout)
			return false, err
		}
	}
	definition := filepath.Join(checkout, entry.Path)
	if validate != nil {
		if err := validate(definition); err != nil {
			os.RemoveAll(checkout)
			kept := "no earlier definition to keep"
			if current != "" {
				kept = "kept " + current[:12]
			}
			return false, fmt.Errorf("the definition at %s is invalid (%s): %w", sha[:12], kept, err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "current"), []byte(sha+"\n"), 0o644); err != nil {
		return false, err
	}
	// The replaced definition stays for a while: the dashboard, the watch and
	// the runs going on (and their agents, through FACTORY_CONFIG) still
	// point at it. Its clock starts now.
	if current != "" {
		now := time.Now()
		os.Chtimes(filepath.Join(base, current), now, now)
	}
	pruneReplaced(base, sha)
	return true, nil
}

// KeepReplaced is how long a replaced definition stays in the cache.
var KeepReplaced = 7 * 24 * time.Hour

var commitDir = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// pruneReplaced removes the definitions other than current that were
// replaced more than KeepReplaced ago.
func pruneReplaced(base, current string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == current || !commitDir.MatchString(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > KeepReplaced {
			os.RemoveAll(filepath.Join(base, entry.Name()))
		}
	}
}

func (r *Registry) repoDir(entry Entry) string {
	return filepath.Join(r.Cache, gitcache.Key(entry.Source))
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}
