package agents

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Not in skills/: that path auto-merges, so a skills PR could weaken its own guard.
// Not left to kagent: limits mirrored from v1.0.1 fail here instead of at Actor start.
//
//	https://github.com/kagent-dev/kagent/blob/v1.0.1/go/api/v1alpha3/agenttemplate_types.go
//	https://github.com/kagent-dev/kagent/blob/v1.0.1/go/core/pkg/agentplugins/materialize.go
var (
	skillsImageRe = regexp.MustCompile(`^ghcr\.io/dak2/agent-platform/skills@sha256:[0-9a-f]{64}$`)
	skillNameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

const (
	maxSkillsPerPlugin = 50
	maxPackageEntries  = 10_000
	maxPackageBytes    = 100 << 20
	pluginSchema       = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
)

type skillsPatch struct {
	Spec struct {
		Plugins []struct {
			Source struct {
				OCI  string `yaml:"oci"`
				Path string `yaml:"path"`
			} `yaml:"source"`
			Skills []string `yaml:"skills"`
		} `yaml:"plugins"`
	} `yaml:"spec"`
}

func TestSkillsPatch(t *testing.T) {
	p := readSkillsPatch(t)
	if len(p.Spec.Plugins) == 0 {
		t.Fatal("skills/kagent.yaml selects no plugins")
	}
	seen := map[string]bool{}
	paths := map[string]bool{}
	image := p.Spec.Plugins[0].Source.OCI
	for _, pl := range p.Spec.Plugins {
		src := pl.Source
		// Not other registries: a skills PR auto-merges, so it must not point agents at an image this repo did not build.
		if !skillsImageRe.MatchString(src.OCI) || strings.HasSuffix(src.OCI, strings.Repeat("0", 64)) {
			t.Errorf("oci %q: want a pinned ghcr.io/dak2/agent-platform/skills digest", src.OCI)
		}
		// Not one digest per plugin: each distinct image is a volume, and kagent allows 29.
		if src.OCI != image {
			t.Errorf("oci %q differs from %q; use one skills image", src.OCI, image)
		}
		if !skillNameRe.MatchString(src.Path) || paths[src.Path] {
			t.Errorf("path %q: want a unique top-level directory", src.Path)
		}
		paths[src.Path] = true
		if n := len(pl.Skills); n == 0 || n > maxSkillsPerPlugin {
			t.Errorf("%s: %d skills, want 1..%d", src.Path, n, maxSkillsPerPlugin)
		}
		for _, s := range pl.Skills {
			if !skillNameRe.MatchString(s) || seen[s] {
				t.Errorf("%s: skill %q is invalid or selected twice", src.Path, s)
			}
			seen[s] = true
		}
	}
}

// Not run by default: needs the tree scripts/build-skills.sh fetches and passes as SKILLS_TREE.
func TestSkillsTree(t *testing.T) {
	root := os.Getenv("SKILLS_TREE")
	if root == "" {
		t.Skip("SKILLS_TREE not set")
	}
	var entries int
	var size int64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		entries++
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.Mode().IsRegular():
			size += info.Size()
		case info.IsDir():
		case info.Mode()&fs.ModeSymlink != 0:
			// Not resolved: kagent rejects links that leave the skill, so none is simplest.
			t.Errorf("%s: symlink", path)
		default:
			t.Errorf("%s: unsupported file type %s", path, info.Mode())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if entries > maxPackageEntries || size > maxPackageBytes {
		t.Errorf("tree has %d entries and %d bytes; kagent allows %d and %d", entries, size, maxPackageEntries, maxPackageBytes)
	}
	plugins := readSkillsPatch(t).Spec.Plugins
	tops, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var pkgs, sel []string
	for _, e := range tops {
		if e.IsDir() {
			pkgs = append(pkgs, e.Name())
		}
	}
	for _, pl := range plugins {
		sel = append(sel, pl.Source.Path)
	}
	// Not a subset: a package missing from skills/kagent.yaml would ship but never load.
	if slices.Sort(sel); !slices.Equal(pkgs, sel) {
		t.Errorf("image packages %v, skills/kagent.yaml selects %v", pkgs, sel)
	}
	for _, pl := range plugins {
		dir := filepath.Join(root, pl.Source.Path)
		var m struct {
			Schema string `json:"$schema"`
			Name   string `json:"name"`
		}
		b, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		if err != nil || m.Schema != pluginSchema || m.Name != pl.Source.Path {
			t.Errorf("%s/plugin.json: want Agent Plugins schema and name %q (%v)", pl.Source.Path, pl.Source.Path, err)
		}
		des, err := os.ReadDir(filepath.Join(dir, "skills"))
		if err != nil {
			t.Fatal(err)
		}
		var have []string
		for _, d := range des {
			have = append(have, d.Name())
			if err := checkFrontmatter(filepath.Join(dir, "skills", d.Name(), "SKILL.md"), d.Name()); err != nil {
				t.Errorf("%s/skills/%s: %v", pl.Source.Path, d.Name(), err)
			}
		}
		want := slices.Sorted(slices.Values(pl.Skills))
		if !slices.Equal(have, want) {
			t.Errorf("%s: image has %v, skills/kagent.yaml selects %v", pl.Source.Path, have, want)
		}
	}
}

// Not lenient: the Go ADK decodes with KnownFields, and one bad SKILL.md stops the agent from starting.
// https://github.com/google/adk-go/blob/v2.6.0/tool/skilltoolset/skill/frontmatter.go
func checkFrontmatter(path, dir string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s, ok := strings.CutPrefix(string(b), "---\n")
	if !ok {
		return fmt.Errorf("no frontmatter")
	}
	head, _, ok := strings.Cut(s, "\n---\n")
	if !ok {
		return fmt.Errorf("unterminated frontmatter")
	}
	var fm struct {
		Name          string            `yaml:"name"`
		Description   string            `yaml:"description"`
		License       string            `yaml:"license"`
		Compatibility string            `yaml:"compatibility"`
		Metadata      map[string]string `yaml:"metadata"`
		AllowedTools  yaml.Node         `yaml:"allowed-tools"`
	}
	d := yaml.NewDecoder(strings.NewReader(head))
	d.KnownFields(true)
	if err := d.Decode(&fm); err != nil {
		return err
	}
	if fm.Name != dir || !skillNameRe.MatchString(fm.Name) || len(fm.Name) > 64 || strings.Contains(fm.Name, "--") {
		return fmt.Errorf("name %q must match its directory and the spec", fm.Name)
	}
	if n := utf8.RuneCountInString(fm.Description); n == 0 || n > 1024 {
		return fmt.Errorf("description has %d characters, want 1..1024", n)
	}
	return nil
}

func readSkillsPatch(t *testing.T) skillsPatch {
	t.Helper()
	b, err := os.ReadFile("../skills/kagent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var p skillsPatch
	if err := yaml.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p
}
