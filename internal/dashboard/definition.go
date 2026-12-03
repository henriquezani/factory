package dashboard

import (
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	factory "github.com/henriquezani/factory"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/skills"
)

// Definition is a factory's definition, to read on its page.
type Definition struct {
	Factory string `json:"factory"`
	Root    string `json:"root"`
	// Error is why the definition does not load, as factory check says.
	Error string `json:"error,omitempty"`
	// Problems are the rest of what factory check finds.
	Problems []string `json:"problems"`
	Files    []File   `json:"files"`
	Agents   []Agent  `json:"agents"`
	Pipeline string   `json:"pipeline"`
}

// File is a text file of the definition directory.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Agent is an agent the factory can use.
type Agent struct {
	Name string `json:"name"`
	// Source is default (built into the binary) or factory
	// (agents/<name>.md, replacing a default of the same name).
	Source string `json:"source"`
	// Stages are the stages that run it.
	Stages []string `json:"stages"`
	Model  string   `json:"model,omitempty"`
}

const (
	maxFiles    = 100
	maxFileSize = 256 << 10
)

func (s *Server) definition(w http.ResponseWriter, r *http.Request) {
	f, ok := s.pick(w, r)
	if !ok {
		return
	}
	definition := Definition{Factory: f.Name, Error: f.Error, Problems: []string{}, Files: []File{}, Agents: []Agent{}}
	if f.Config == nil {
		writeJSON(w, http.StatusOK, definition)
		return
	}
	cfg := f.Config
	definition.Root, definition.Problems, definition.Pipeline = cfg.Root, s.problems()[f.Name], cfg.Describe()
	definition.Files = readFiles(cfg.Root)
	all, err := factory.Agents(cfg.Root)
	if err != nil {
		definition.Problems = append(definition.Problems, err.Error())
	}
	defaults := factory.DefaultAgents()
	for _, name := range slices.Sorted(maps.Keys(all)) {
		agent := Agent{Name: name, Source: "default", Stages: []string{}, Model: cfg.Agents[name].Model}
		if _, err := os.Stat(filepath.Join(cfg.Root, "agents", name+".md")); err == nil || !slices.Contains(defaults, name) {
			agent.Source = "factory"
		}
		for _, stage := range cfg.Pipeline.Stages {
			if stage.Agent == name {
				agent.Stages = append(agent.Stages, stage.Name)
			}
		}
		definition.Agents = append(definition.Agents, agent)
	}
	writeJSON(w, http.StatusOK, definition)
}

// readFiles reads the text files of the definition directory, factory.yaml
// first, leaving out hidden ones and those too big to show.
func readFiles(root string) []File {
	files := []File{}
	filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || len(files) == maxFiles {
			return nil
		}
		if path != root && strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.Size() > maxFileSize {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(data) {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		files = append(files, File{Path: filepath.ToSlash(rel), Content: string(data)})
		return nil
	})
	slices.SortStableFunc(files, func(a, b File) int {
		if (a.Path == "factory.yaml") != (b.Path == "factory.yaml") {
			if a.Path == "factory.yaml" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return files
}

// skillProblems is what is wrong with the definition's skills.
func skillProblems(cfg *config.Config) []string {
	all, err := factory.Agents(cfg.Root)
	if err != nil {
		return []string{err.Error()}
	}
	return skills.Check(cfg.Root, slices.Sorted(maps.Keys(all)))
}
