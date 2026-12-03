// Package skills gathers the skills an agent of a factory can use. They
// come from the definition and from other repositories:
//
//	skills/<name>/SKILL.md                  every agent
//	agent-skills/<agent>/<name>/SKILL.md    only that agent
//	skills/refs.yaml                        skills of other repositories,
//	                                        pinned to a commit
//
// A skill of the same name from a later source replaces an earlier one:
// other repositories, then skills/, then agent-skills/.
package skills

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/henriquezani/factory/internal/gitcache"
)

// Skill is one skill an agent gets.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Dir is the folder with SKILL.md and its supporting files.
	Dir string `json:"dir"`
	// From says where it came from: skills/, agent-skills/<agent>/ or
	// <source>@<sha>.
	From string `json:"from"`
}

// Ref takes skills from another repository.
type Ref struct {
	// Source is host/owner/repo@<full commit SHA>, or any git URL or path
	// followed by @<sha>.
	Source string `yaml:"source"`
	// Include names the skills to take: their frontmatter name, or the path
	// of their folder in the repository.
	Include []string `yaml:"include"`
	// Agents limits the skills to these agents; every agent when empty.
	Agents []string `yaml:"agents"`
}

// Split separates the repository from the commit.
func (r Ref) Split() (string, string, error) {
	at := strings.LastIndex(r.Source, "@")
	if at <= 0 {
		return "", "", fmt.Errorf("skills/refs.yaml: %q must end with @<full commit SHA>", r.Source)
	}
	source, sha := r.Source[:at], r.Source[at+1:]
	if !gitcache.FullSHA.MatchString(sha) {
		return "", "", fmt.Errorf("skills/refs.yaml: %q must be pinned to a full 40-character commit SHA, not %q", source, sha)
	}
	return source, sha, nil
}

// ForAgent says whether the ref's skills go to the agent.
func (r Ref) ForAgent(agent string) bool {
	return len(r.Agents) == 0 || slices.Contains(r.Agents, agent)
}

// LoadRefs reads skills/refs.yaml of the definition; none when it is not
// there.
func LoadRefs(definition string) ([]Ref, error) {
	data, err := os.ReadFile(filepath.Join(definition, "skills", "refs.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var refs []Ref
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&refs); err != nil {
		return nil, fmt.Errorf("skills/refs.yaml: %w", err)
	}
	return refs, nil
}

// DefaultCache is where skills of other repositories are kept:
// $FACTORY_SKILLS_CACHE, or factory/skills in the user's cache directory.
func DefaultCache() (string, error) {
	if dir := os.Getenv("FACTORY_SKILLS_CACHE"); dir != "" {
		return dir, nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "factory", "skills"), nil
}

// For returns the skills the agent gets, by name, fetching the commits of
// other repositories into cache when they are not there yet.
func For(definition, cache, agent string) ([]Skill, error) {
	byName := map[string]Skill{}
	refs, err := LoadRefs(definition)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if !ref.ForAgent(agent) {
			continue
		}
		source, sha, err := ref.Split()
		if err != nil {
			return nil, err
		}
		dir, err := gitcache.Checkout(cache, source, sha)
		if err != nil {
			return nil, err
		}
		found, err := find(dir, source+"@"+sha[:12])
		if err != nil {
			return nil, err
		}
		for _, include := range ref.Include {
			skill, ok := match(found, dir, include)
			if !ok {
				return nil, fmt.Errorf("skills/refs.yaml: %s has no skill %q", ref.Source, include)
			}
			byName[skill.Name] = skill
		}
	}
	for _, local := range []struct{ dir, from string }{
		{filepath.Join(definition, "skills"), "skills/"},
		{filepath.Join(definition, "agent-skills", agent), "agent-skills/" + agent + "/"},
	} {
		found, err := folders(local.dir, local.from)
		if err != nil {
			return nil, err
		}
		for _, skill := range found {
			byName[skill.Name] = skill
		}
	}
	var list []Skill
	for _, name := range sortedKeys(byName) {
		list = append(list, byName[name])
	}
	return list, nil
}

// Check finds what is wrong with the definition's skills without the
// network: refs.yaml, the agents it and agent-skills/ name, and each local
// skill's frontmatter.
func Check(definition string, agents []string) []string {
	var problems []string
	refs, err := LoadRefs(definition)
	if err != nil {
		problems = append(problems, err.Error())
	}
	for _, ref := range refs {
		if _, _, err := ref.Split(); err != nil {
			problems = append(problems, err.Error())
		}
		if len(ref.Include) == 0 {
			problems = append(problems, fmt.Sprintf("skills/refs.yaml: %s includes no skill", ref.Source))
		}
		for _, agent := range ref.Agents {
			if !slices.Contains(agents, agent) {
				problems = append(problems, fmt.Sprintf("skills/refs.yaml: unknown agent %q", agent))
			}
		}
	}
	if _, err := folders(filepath.Join(definition, "skills"), "skills/"); err != nil {
		problems = append(problems, err.Error())
	}
	entries, _ := os.ReadDir(filepath.Join(definition, "agent-skills"))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if !slices.Contains(agents, entry.Name()) {
			problems = append(problems, fmt.Sprintf("agent-skills/%s: no agent named %s", entry.Name(), entry.Name()))
		}
		if _, err := folders(filepath.Join(definition, "agent-skills", entry.Name()), "agent-skills/"+entry.Name()+"/"); err != nil {
			problems = append(problems, err.Error())
		}
	}
	return problems
}

// folders reads the skills directly under dir: <dir>/<name>/SKILL.md, whose
// frontmatter name must be the folder's.
func folders(dir, from string) ([]Skill, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Skill
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		folder := filepath.Join(dir, entry.Name())
		content, err := os.ReadFile(filepath.Join(folder, "SKILL.md"))
		if err != nil {
			continue
		}
		name, description := frontmatter(content)
		if name != entry.Name() {
			return nil, fmt.Errorf("%s%s/SKILL.md: its frontmatter must have name: %s (found %q)", from, entry.Name(), entry.Name(), name)
		}
		list = append(list, Skill{Name: name, Description: description, Dir: folder, From: from})
	}
	return list, nil
}

// find walks a repository for every folder with a SKILL.md.
func find(root, from string) ([]Skill, error) {
	var list []Skill
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if entry.IsDir() || entry.Name() != "SKILL.md" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name, description := frontmatter(content)
		if name == "" {
			name = filepath.Base(filepath.Dir(path))
		}
		list = append(list, Skill{Name: name, Description: description, Dir: filepath.Dir(path), From: from})
		return nil
	})
	return list, err
}

// match finds an included skill by its name or by the path of its folder.
func match(found []Skill, root, include string) (Skill, bool) {
	path := strings.TrimSuffix(strings.TrimSuffix(include, "/SKILL.md"), "/")
	for _, skill := range found {
		relative, _ := filepath.Rel(root, skill.Dir)
		if skill.Name == include || relative == path {
			return skill, true
		}
	}
	return Skill{}, false
}

// frontmatter reads name and description from a SKILL.md.
func frontmatter(content []byte) (string, string) {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", ""
	}
	header, _, _ := strings.Cut(rest, "\n---")
	var fields struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if yaml.Unmarshal([]byte(header), &fields) != nil {
		return "", ""
	}
	return fields.Name, strings.TrimSpace(fields.Description)
}

func sortedKeys(m map[string]Skill) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
