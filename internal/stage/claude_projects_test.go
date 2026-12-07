package stage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/platform"
	"github.com/konono/aw/v4/internal/profile"
)

func TestClaudeProjectDirName(t *testing.T) {
	tests := []struct {
		dir  string
		want string
	}{
		{"/Users/alice/ghq/github.com/example/aw", "-Users-alice-ghq-github-com-example-aw"},
		{"/Users/alice/.config/x", "-Users-alice--config-x"},
		{"/home/a_b/my-repo", "-home-a-b-my-repo"},
		{"/work/日本", "-work---"},
		{"/work/\U0001F600", "-work---"},
		{"/c/Users/x y", "-c-Users-x-y"},
	}
	for _, tt := range tests {
		got, ok := claudeProjectDirName(tt.dir)
		if !ok || got != tt.want {
			t.Errorf("claudeProjectDirName(%q) = %q, %v; want %q, true", tt.dir, got, ok, tt.want)
		}
	}

	if _, ok := claudeProjectDirName("/" + strings.Repeat("a", claudeProjectDirMaxLen)); ok {
		t.Error("a name longer than the limit should not be reproduced")
	}
	if _, ok := claudeProjectDirName(""); ok {
		t.Error("an empty path should not be reproduced")
	}
}

type projectsFixture struct {
	home, workDir, stageDir string
	ec                      *pipeline.ExecutionContext
}

func newProjectsFixture(t *testing.T, p profile.Profile) projectsFixture {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CLAUDE_HOME", "")
	root := t.TempDir()
	f := projectsFixture{
		home:     filepath.Join(root, "home"),
		workDir:  filepath.Join(root, "work", "repo"),
		stageDir: filepath.Join(root, "home", ".agent-workspace", "claude"),
	}
	for _, d := range []string{f.home, f.workDir, f.stageDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.ec = &pipeline.ExecutionContext{Profile: p, HomeDir: f.home, WorkDir: f.workDir}
	return f
}

func (f projectsFixture) projectName(t *testing.T) string {
	t.Helper()
	name, ok := claudeProjectDirName(f.workDir)
	if !ok {
		t.Fatalf("test path %q is not reproducible", f.workDir)
	}
	return name
}

func writeFile(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !mtime.IsZero() {
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestClaudeProjectsMount_MountsOnlyTheCurrentProject(t *testing.T) {
	f := newProjectsFixture(t, profile.Profile{})
	name := f.projectName(t)

	m, err := claudeProjectsMount(f.ec, "claude", f.stageDir, "/home/agent/.claude")
	if err != nil {
		t.Fatalf("claudeProjectsMount() error: %v", err)
	}
	if m == nil {
		t.Fatal("expected a mount")
		return
	}
	wantSource := filepath.Join(f.home, ".claude", "projects", name)
	if m.Source != wantSource {
		t.Errorf("Source = %q, want %q", m.Source, wantSource)
	}
	// On Windows the container sees the project at a different path
	// (C:\x -> /c/x), so its directory name differs from the host's.
	containerName, ok := claudeProjectDirName(platform.ToContainerPath(f.workDir))
	if !ok {
		t.Fatal("container path is not reproducible")
	}
	if want := "/home/agent/.claude/projects/" + containerName; m.Target != want {
		t.Errorf("Target = %q, want %q", m.Target, want)
	}
	if m.ReadOnly {
		t.Error("the mount must be writable so the container can save transcripts")
	}
	if info, err := os.Stat(wantSource); err != nil || !info.IsDir() {
		t.Errorf("host project dir should be created: %v", err)
	}
}

func TestClaudeProjectsMount_HonoursClaudeConfigDir(t *testing.T) {
	f := newProjectsFixture(t, profile.Profile{})
	cfg := filepath.Join(t.TempDir(), "claude-config")
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)

	m, err := claudeProjectsMount(f.ec, "claude", f.stageDir, "/home/agent/.claude")
	if err != nil || m == nil {
		t.Fatalf("claudeProjectsMount() = %v, %v", m, err)
	}
	if want := filepath.Join(cfg, "projects", f.projectName(t)); m.Source != want {
		t.Errorf("Source = %q, want %q", m.Source, want)
	}
}

func TestClaudeProjectsMount_Skipped(t *testing.T) {
	off := false
	tests := []struct {
		name    string
		profile profile.Profile
		tool    string
		stage   bool
	}{
		{"opted out", profile.Profile{ShareClaudeProjects: &off}, "claude", true},
		{"other tool", profile.Profile{}, "codex", true},
		{"no tool config staged", profile.Profile{}, "claude", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newProjectsFixture(t, tt.profile)
			stage, containerDir := "", ""
			if tt.stage {
				stage, containerDir = f.stageDir, "/home/agent/.claude"
			}
			m, err := claudeProjectsMount(f.ec, tt.tool, stage, containerDir)
			if err != nil || m != nil {
				t.Fatalf("claudeProjectsMount() = %v, %v; want nil, nil", m, err)
			}
			if _, err := os.Stat(filepath.Join(f.home, ".claude", "projects")); !os.IsNotExist(err) {
				t.Errorf("nothing should be created on the host, got err=%v", err)
			}
		})
	}
}

func TestClaudeProjectsMount_MigratesWithoutOverwriting(t *testing.T) {
	f := newProjectsFixture(t, profile.Profile{})
	name := f.projectName(t)
	oldDir := filepath.Join(f.stageDir, "projects", name)
	hostDir := filepath.Join(f.home, ".claude", "projects", name)
	old := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	writeFile(t, filepath.Join(oldDir, "aw-session.jsonl"), "from aw", old)
	writeFile(t, filepath.Join(oldDir, "memory", "MEMORY.md"), "aw memory", old)
	writeFile(t, filepath.Join(oldDir, "both.jsonl"), "aw copy", old)
	writeFile(t, filepath.Join(hostDir, "both.jsonl"), "host copy", time.Time{})
	writeFile(t, filepath.Join(hostDir, "host-session.jsonl"), "from host", time.Time{})
	// another project in aw's store must not be touched
	writeFile(t, filepath.Join(f.stageDir, "projects", "-other-project", "x.jsonl"), "other", old)

	if _, err := claudeProjectsMount(f.ec, "claude", f.stageDir, "/home/agent/.claude"); err != nil {
		t.Fatalf("claudeProjectsMount() error: %v", err)
	}

	for rel, want := range map[string]string{
		"aw-session.jsonl":   "from aw",
		"memory/MEMORY.md":   "aw memory",
		"both.jsonl":         "host copy",
		"host-session.jsonl": "from host",
	} {
		if got := readFile(t, filepath.Join(hostDir, rel)); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	info, err := os.Stat(filepath.Join(hostDir, "aw-session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Errorf("mtime = %v, want %v (kept so transcript cleanup sees the real age)", info.ModTime(), old)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".claude", "projects", "-other-project")); !os.IsNotExist(err) {
		t.Errorf("other projects must not be copied, got err=%v", err)
	}
	if got := readFile(t, filepath.Join(oldDir, "aw-session.jsonl")); got != "from aw" {
		t.Errorf("the old store must be left in place, got %q", got)
	}
}

func TestClaudeProjectsMount_MigratesOnlyOnce(t *testing.T) {
	f := newProjectsFixture(t, profile.Profile{})
	name := f.projectName(t)
	oldDir := filepath.Join(f.stageDir, "projects", name)
	hostDir := filepath.Join(f.home, ".claude", "projects", name)
	writeFile(t, filepath.Join(oldDir, "s.jsonl"), "aw", time.Time{})

	if _, err := claudeProjectsMount(f.ec, "claude", f.stageDir, "/home/agent/.claude"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(hostDir, "s.jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err := claudeProjectsMount(f.ec, "claude", f.stageDir, "/home/agent/.claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(hostDir, "s.jsonl")); !os.IsNotExist(err) {
		t.Errorf("a transcript deleted on the host must not come back, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(hostDir, claudeMigratedMarker)); !os.IsNotExist(err) {
		t.Errorf("the marker belongs in the old store, not the host dir, got err=%v", err)
	}
}

func TestMigrateClaudeProject_CountsCopiedFiles(t *testing.T) {
	root := t.TempDir()
	oldDir, hostDir := filepath.Join(root, "old"), filepath.Join(root, "host")
	writeFile(t, filepath.Join(oldDir, "a.jsonl"), "a", time.Time{})
	writeFile(t, filepath.Join(oldDir, "b.jsonl"), "b", time.Time{})
	writeFile(t, filepath.Join(hostDir, "b.jsonl"), "host b", time.Time{})

	n, err := migrateClaudeProject(oldDir, hostDir)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("copied = %d, want 1", n)
	}

	n, err = migrateClaudeProject(filepath.Join(root, "missing"), hostDir)
	if err != nil || n != 0 {
		t.Errorf("missing old dir: got %d, %v; want 0, nil", n, err)
	}
}

func TestEffectiveShareClaudeProjects(t *testing.T) {
	on, off := true, false
	if !(&profile.Profile{}).EffectiveShareClaudeProjects() {
		t.Error("sharing should default to on")
	}
	if !(&profile.Profile{ShareClaudeProjects: &on}).EffectiveShareClaudeProjects() {
		t.Error("share_claude_projects: true should share")
	}
	if (&profile.Profile{ShareClaudeProjects: &off}).EffectiveShareClaudeProjects() {
		t.Error("share_claude_projects: false should not share")
	}
}
