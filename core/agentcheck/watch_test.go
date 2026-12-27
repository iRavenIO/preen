package agentcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// watchHome makes a home in a temporary folder with the given files and returns
// its resolved path.
func watchHome(t *testing.T, files ...string) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func watchPlaces(patterns ...string) (out []Place) {
	for _, p := range patterns {
		out = append(out, Place{Root: RootHome, Pattern: p})
	}
	return out
}

func TestWatchFoldersComeFromThePlaces(t *testing.T) {
	home := watchHome(t, ".codex/config.toml", ".claude/projects/p/memory/a.md",
		"Library/Application Support/Claude/claude_desktop_config.json", "code/app/AGENTS.md")
	places := append(watchPlaces(".codex/config.toml", ".claude/projects/*/memory/*.md",
		"Library/Application Support/Claude/claude_desktop_config.json", ".cursor/mcp.json"),
		Place{Root: RootProject, Pattern: "AGENTS.md"})
	got := Watch(home, []string{home + "/code/app", home + "/gone"}, places)
	want := []string{home + "/.codex", home + "/.claude/projects",
		home + "/Library/Application Support/Claude", home + "/code/app"}
	if !slices.Equal(got.Folders, want) || got.Cut || len(got.Files) != 0 {
		t.Fatalf("folders %q files %q cut %v", got.Folders, got.Files, got.Cut)
	}
	if !slices.Contains(got.Match.Home, home+"/.claude/projects/*/memory/*.md") ||
		!slices.Equal(got.Match.Inside, []string{"AGENTS.md"}) ||
		!slices.Equal(got.Match.Projects, []string{home + "/code/app"}) || !slices.Contains(got.Match.Skip, "node_modules") {
		t.Fatalf("match %+v", got.Match)
	}
}

func TestWatchLeavesOutHomeAndSecrets(t *testing.T) {
	home := watchHome(t, ".claude.json", "Library/x.json", ".ssh/a.md", "Library/Keychains/a.md", "Library/Other/a.md",
		"real/a.md", ".aws/b/AGENTS.md")
	if err := os.Symlink(home+"/real", home+"/linked"); err != nil {
		t.Fatal(err)
	}
	places := append(watchPlaces(".claude.json", "Library/x.json", "*.md", "Library/*.json", ".ssh/a.md",
		"Library/Keychains/a.md", "Library/Other/a.md", "linked/a.md", "absent.yml"),
		Place{Root: RootProject, Pattern: "AGENTS.md"})
	got := Watch(home, []string{home, filepath.Dir(home), home + "/Library", home + "/.aws/b", home + "/linked"}, places)
	if len(got.Folders) != 0 || len(got.Match.Projects) != 0 {
		t.Fatalf("folders %q projects %q", got.Folders, got.Match.Projects)
	}
	if want := []string{home + "/.claude.json"}; !slices.Equal(got.Files, want) {
		t.Fatalf("files %q", got.Files)
	}
}

func TestWatchNamesNoFolderTwice(t *testing.T) {
	home := watchHome(t, ".claude/CLAUDE.md", ".claude/hooks/a.sh", "code/app/sub/AGENTS.md")
	places := append(watchPlaces(".claude/hooks/**", ".claude/CLAUDE.md", ".claude/skills/**/*.md", ".claude/hooks/*"),
		Place{Root: RootProject, Pattern: "AGENTS.md"}, Place{Root: RootProject, Pattern: "AGENTS.md"})
	got := Watch(home, []string{home + "/code/app/sub", home + "/code/app", home + "/code/app", home + "/.claude/hooks"}, places)
	if want := []string{home + "/.claude", home + "/code/app"}; !slices.Equal(got.Folders, want) {
		t.Fatalf("folders %q", got.Folders)
	}
	if len(got.Match.Inside) != 1 {
		t.Fatalf("inside %q", got.Match.Inside)
	}
}

func TestWatchIsBounded(t *testing.T) {
	var files []string
	for i := range MaxWatchFolders + 5 {
		files = append(files, fmt.Sprintf("p/%03d/AGENTS.md", i))
	}
	home := watchHome(t, files...)
	var projects []string
	for _, f := range files {
		projects = append(projects, home+"/"+strings.TrimSuffix(f, "/AGENTS.md"))
	}
	got := Watch(home, projects, []Place{{Root: RootProject, Pattern: "AGENTS.md"}})
	if len(got.Folders) != MaxWatchFolders || !got.Cut {
		t.Fatalf("%d folders, cut %v", len(got.Folders), got.Cut)
	}
}
