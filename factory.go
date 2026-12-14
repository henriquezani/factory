// Package factory holds what the factory binary ships besides its code: the
// default agents, which a factory's definition can replace or add to by name,
// the Claude Code plugin they run in, and the built-in pipelines a factory
// extends.
package factory

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed agents/*.md
var defaultAgents embed.FS

//go:embed blueprints/*.yaml
var blueprints embed.FS

// Docs is the engine's README: every command and every key of factory.yaml,
// printed by factory docs for whoever writes a definition away from this
// repository (the /factory:setup skill).
//
//go:embed README.md
var Docs string

// Blueprint returns a pipeline built into the binary, which a factory uses
// with pipeline.extends: <name>.
func Blueprint(name string) ([]byte, error) {
	content, err := blueprints.ReadFile("blueprints/" + name + ".yaml")
	if err != nil {
		entries, _ := fs.ReadDir(blueprints, "blueprints")
		var names []string
		for _, entry := range entries {
			names = append(names, strings.TrimSuffix(entry.Name(), ".yaml"))
		}
		return nil, fmt.Errorf("no built-in pipeline %q; use one of: %s", name, strings.Join(names, ", "))
	}
	return content, nil
}

// DefaultAgents returns the names of the agents built into the binary.
func DefaultAgents() []string {
	entries, _ := fs.ReadDir(defaultAgents, "agents")
	var names []string
	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), ".md"))
	}
	return names
}

// Agents returns every agent a factory can use, by name: the defaults built
// into the binary and the definition's agents/<name>.md, which replace a
// default of the same name. An agent's frontmatter name must match its file.
func Agents(definition string) (map[string][]byte, error) {
	agents := map[string][]byte{}
	for _, name := range DefaultAgents() {
		content, err := defaultAgents.ReadFile("agents/" + name + ".md")
		if err != nil {
			return nil, err
		}
		agents[name] = content
	}
	if definition == "" {
		return agents, nil
	}
	dir := filepath.Join(definition, "agents")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return agents, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".md")
		if !ok || entry.IsDir() {
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		if declared := frontmatterName(content); declared != name {
			return nil, fmt.Errorf("agents/%s: its frontmatter must start with --- and have name: %s (found %q)", entry.Name(), name, declared)
		}
		agents[name] = content
	}
	return agents, nil
}

// frontmatterName reads the name: line of a Markdown file's YAML frontmatter.
func frontmatterName(content []byte) string {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return ""
	}
	header, _, _ := strings.Cut(rest, "\n---")
	for _, line := range strings.Split(header, "\n") {
		if value, ok := strings.CutPrefix(line, "name:"); ok {
			return strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return ""
}

// Body is an agent's file without its YAML frontmatter.
func Body(content []byte) string {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return text
	}
	_, body, found := strings.Cut(rest, "\n---")
	if !found {
		return text
	}
	return strings.TrimLeft(body, "\n")
}

// WritePlugin writes a Claude Code plugin named name into dir with the
// given agents and skills (name → the folder with its SKILL.md, copied with
// its supporting files), so a session started with --plugin-dir dir can
// run --agent <name>:<agent> and use the skills.
func WritePlugin(dir, name string, agents map[string][]byte, skills map[string]string) error {
	if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o755); err != nil {
		return err
	}
	manifest, err := json.MarshalIndent(map[string]string{
		"name":        name,
		"version":     "0.0.0",
		"description": "Agents and skills of a software factory, written by factory run for one session",
	}, "", "    ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude-plugin", "plugin.json"), append(manifest, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "agents"), 0o755); err != nil {
		return err
	}
	for _, agent := range slices.Sorted(maps.Keys(agents)) {
		if err := os.WriteFile(filepath.Join(dir, "agents", agent+".md"), agents[agent], 0o644); err != nil {
			return err
		}
	}
	for _, skill := range slices.Sorted(maps.Keys(skills)) {
		if err := os.CopyFS(filepath.Join(dir, "skills", skill), os.DirFS(skills[skill])); err != nil {
			return fmt.Errorf("skill %s: %w", skill, err)
		}
	}
	return nil
}

// WithModel sets the model: of an agent's frontmatter.
func WithModel(content []byte, model string) []byte {
	return setField(content, "model", func(string) string { return model })
}

// WithTool adds a tool to the tools: of an agent's frontmatter, when the
// agent lists its tools and the tool is not among them.
func WithTool(content []byte, tool string) []byte {
	return setField(content, "tools", func(value string) string {
		if value == "" {
			return ""
		}
		for _, existing := range strings.Split(value, ",") {
			if strings.TrimSpace(existing) == tool {
				return value
			}
		}
		return value + ", " + tool
	})
}

// setField rewrites one field of the YAML frontmatter; change gets the
// current value ("" when absent) and returns the new one, "" to leave the
// file as it is.
func setField(content []byte, field string, change func(string) string) []byte {
	text := string(content)
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return content
	}
	header, body, found := strings.Cut(rest, "\n---")
	if !found {
		return content
	}
	lines := strings.Split(header, "\n")
	for i, line := range lines {
		if value, ok := strings.CutPrefix(line, field+":"); ok {
			updated := change(strings.TrimSpace(value))
			if updated == "" {
				return content
			}
			lines[i] = field + ": " + updated
			return []byte("---\n" + strings.Join(lines, "\n") + "\n---" + body)
		}
	}
	updated := change("")
	if updated == "" {
		return content
	}
	lines = append(lines, field+": "+updated)
	return []byte("---\n" + strings.Join(lines, "\n") + "\n---" + body)
}
