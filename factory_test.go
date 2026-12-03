package factory

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestDefaultAgents(t *testing.T) {
	names := DefaultAgents()
	for _, want := range []string{"analyst", "developer", "reviewer", "tester"} {
		if !slices.Contains(names, want) {
			t.Fatalf("missing default agent %s in %v", want, names)
		}
	}
	agents, err := Agents("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(agents["reviewer"]), "name: reviewer") {
		t.Fatal("the default reviewer is not the embedded file")
	}
}

func TestDefinitionAgentsReplaceAndAdd(t *testing.T) {
	definition := t.TempDir()
	write(t, filepath.Join(definition, "agents", "reviewer.md"), "---\nname: reviewer\n---\nMy reviewer.\n")
	write(t, filepath.Join(definition, "agents", "security.md"), "---\nname: \"security\"\ndescription: x\n---\nChecks security.\n")
	write(t, filepath.Join(definition, "agents", "notes.txt"), "ignored")

	agents, err := Agents(definition)
	if err != nil {
		t.Fatal(err)
	}
	if string(agents["reviewer"]) != "---\nname: reviewer\n---\nMy reviewer.\n" {
		t.Fatal("the definition's reviewer did not replace the default")
	}
	if agents["security"] == nil || agents["analyst"] == nil {
		t.Fatal("expected the new agent next to the defaults")
	}
	if _, ok := agents["notes"]; ok {
		t.Fatal("a file that is not .md became an agent")
	}
}

func TestAgentNameMustMatchItsFile(t *testing.T) {
	definition := t.TempDir()
	write(t, filepath.Join(definition, "agents", "security.md"), "---\nname: sec\n---\n")
	if _, err := Agents(definition); err == nil || !strings.Contains(err.Error(), "name: security") {
		t.Fatalf("expected a name mismatch error, got %v", err)
	}
}

func TestWritePlugin(t *testing.T) {
	dir := t.TempDir()
	skill := t.TempDir()
	write(t, filepath.Join(skill, "SKILL.md"), "---\nname: spec\n---\n")
	write(t, filepath.Join(skill, "examples", "one.md"), "example")
	if err := WritePlugin(dir, "factory", map[string][]byte{"analyst": []byte("A"), "tester": []byte("T")}, map[string]string{"spec": skill}); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json"))
	if err != nil || !strings.Contains(string(manifest), `"name": "factory"`) {
		t.Fatalf("manifest: %s %v", manifest, err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "agents", "tester.md")); string(content) != "T" {
		t.Fatalf("agent file: %q", content)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "skills", "spec", "examples", "one.md")); string(content) != "example" {
		t.Fatalf("skill files: %q", content)
	}
}

func TestFrontmatterEdits(t *testing.T) {
	agent := []byte("---\nname: reviewer\ntools: Read, Grep, Bash\nmodel: inherit\n---\nBody.\n")
	got := string(WithTool(WithModel(agent, "sonnet"), "Skill"))
	if got != "---\nname: reviewer\ntools: Read, Grep, Bash, Skill\nmodel: sonnet\n---\nBody.\n" {
		t.Fatalf("got %q", got)
	}
	if again := string(WithTool([]byte(got), "Skill")); again != got {
		t.Fatal("added a tool twice")
	}
	noTools := []byte("---\nname: x\n---\nBody.\n")
	if string(WithTool(noTools, "Skill")) != string(noTools) {
		t.Fatal("an agent without a tools list has every tool: leave it")
	}
	if got := string(WithModel(noTools, "opus")); got != "---\nname: x\nmodel: opus\n---\nBody.\n" {
		t.Fatalf("model added: %q", got)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheDocsCarryEveryKeyOfFactoryYAML(t *testing.T) {
	for _, want := range []string{"## factory.yaml", "## Commands", "## Automations"} {
		if !strings.Contains(Docs, want) {
			t.Errorf("the embedded README lacks %q", want)
		}
	}
}

// The plugin's skills (/factory:run, /factory:new, /factory:setup) load only
// when their frontmatter names their folder, and every factory command they
// pre-approve must exist.
func TestThePluginSkillsAreWellFormed(t *testing.T) {
	entries, err := os.ReadDir("skills")
	if err != nil {
		t.Fatal(err)
	}
	commands := regexp.MustCompile(`Bash\(factory ([a-z]+)`)
	var names []string
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join("skills", entry.Name(), "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		text := string(content)
		if !strings.HasPrefix(text, "---\nname: "+entry.Name()+"\ndescription: ") {
			t.Errorf("%s: the frontmatter must start with name: %s and a description", entry.Name(), entry.Name())
		}
		for _, m := range commands.FindAllStringSubmatch(text, -1) {
			if !strings.Contains(Docs, "factory "+m[1]) {
				t.Errorf("%s pre-approves factory %s, which the README does not know", entry.Name(), m[1])
			}
		}
		names = append(names, entry.Name())
	}
	if strings.Join(names, ",") != "new,run,setup" {
		t.Fatalf("skills %v", names)
	}
}
