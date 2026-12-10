package recallshim

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// skipOnWindows skips tests that execute the shell shim or rely on Unix
// permission bits. claude-recall and the shim target macOS and Linux.
func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the recall shim is a POSIX shell script")
	}
}

// fakeBin writes an executable that prints its name and arguments, one per
// line, so a test can see which program the shim ran and with what.
func fakeBin(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	script := "#!/bin/sh\necho " + name + "\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

type shimEnv struct {
	shimDir, binDir, awPath, workDir string
}

func setupShim(t *testing.T) shimEnv {
	t.Helper()
	skipOnWindows(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	root := t.TempDir()
	e := shimEnv{
		shimDir: filepath.Join(root, "shim dir"),
		binDir:  filepath.Join(root, "bin"),
		workDir: filepath.Join(root, "work", "repo"),
	}
	if err := os.MkdirAll(e.workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.awPath = fakeBin(t, filepath.Join(root, "aw's bin"), "aw")
	fakeBin(t, e.binDir, "claude")
	if _, err := Install(e.shimDir, e.awPath, "test"); err != nil {
		t.Fatalf("Install() error: %v", err)
	}
	return e
}

// run runs the shim the way claude-recall does: from the session folder,
// with the shim directory first on PATH.
func (e shimEnv) run(t *testing.T, env []string, args ...string) (lines []string, code int) {
	t.Helper()
	cmd := exec.Command(filepath.Join(e.shimDir, FileName), args...)
	cmd.Dir = e.workDir
	cmd.Env = append([]string{
		"PATH=" + e.shimDir + ":" + e.binDir + ":/usr/bin:/bin",
		"HOME=" + t.TempDir(),
	}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running shim: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return strings.Split(strings.TrimRight(string(out), "\n"), "\n"), code
}

func TestShim_ResumeRunsInAw(t *testing.T) {
	e := setupShim(t)
	got, code := e.run(t, nil, "-r", "abc-123")
	want := []string{"aw", "run", "--", "claude", "-r", "abc-123"}
	if code != 0 || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q (exit %d), want %q", got, code, want)
	}

	got, _ = e.run(t, nil, "--resume", "abc-123")
	if got[0] != "aw" {
		t.Errorf("--resume should go to aw, got %q", got)
	}
}

func TestShim_Profile(t *testing.T) {
	e := setupShim(t)
	got, _ := e.run(t, []string{"AW_RECALL_PROFILE=wclaude"}, "-r", "abc")
	want := []string{"aw", "run", "wclaude", "--", "claude", "-r", "abc"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestShim_OtherUsesGoToRealClaude(t *testing.T) {
	e := setupShim(t)
	for _, args := range [][]string{
		{"--version"},
		{"-p", "two words"},
		{"-r"}, // no session id: let the real claude show its picker
		{"--mcp-config", "x.json", "Use the recall tools"},
	} {
		got, code := e.run(t, nil, args...)
		want := append([]string{"claude"}, args...)
		if code != 0 || strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("args %q: got %q (exit %d), want %q", args, got, code, want)
		}
	}
}

func TestShim_Modes(t *testing.T) {
	e := setupShim(t)

	if got, _ := e.run(t, []string{"AW_RECALL_MODE=host"}, "-r", "abc"); got[0] != "claude" {
		t.Errorf("host mode should run the real claude, got %q", got)
	}
	if got, _ := e.run(t, []string{"AW_RECALL_MODE=auto"}, "-r", "abc"); got[0] != "claude" {
		t.Errorf("auto mode without an aw config should run the real claude, got %q", got)
	}

	// an aw config in a parent folder counts
	if err := os.WriteFile(filepath.Join(filepath.Dir(e.workDir), ".aw.yml"), []byte("profiles: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.run(t, []string{"AW_RECALL_MODE=auto"}, "-r", "abc"); got[0] != "aw" {
		t.Errorf("auto mode with .aw.yml in a parent should run aw, got %q", got)
	}

	got, code := e.run(t, []string{"AW_RECALL_MODE=bogus"}, "-r", "abc")
	if code != 2 || !strings.Contains(strings.Join(got, "\n"), "unknown AW_RECALL_MODE") {
		t.Errorf("unknown mode: got %q (exit %d), want exit 2 with a message", got, code)
	}
}

func TestShim_NoRealClaude(t *testing.T) {
	e := setupShim(t)
	if err := os.Remove(filepath.Join(e.binDir, "claude")); err != nil {
		t.Fatal(err)
	}
	got, code := e.run(t, nil, "--version")
	if code != 127 || !strings.Contains(strings.Join(got, "\n"), "no claude found") {
		t.Errorf("got %q (exit %d), want exit 127", got, code)
	}
}

func TestShim_SkipsItselfThroughSymlinkedPathEntry(t *testing.T) {
	e := setupShim(t)
	link := filepath.Join(t.TempDir(), "shim-link")
	if err := os.Symlink(e.shimDir, link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(e.shimDir, FileName), "--version")
	cmd.Dir = e.workDir
	cmd.Env = []string{"PATH=" + link + ":" + e.shimDir + ":" + e.binDir + ":/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shim failed: %v\n%s", err, out)
	}
	if !strings.HasPrefix(string(out), "claude\n") {
		t.Errorf("shim should skip itself and run the real claude, got %q", out)
	}
}

// A `claude` symlink to the shim in another PATH directory, ahead of the real
// claude, must not make the shim run itself forever.
func TestShim_SkipsSymlinkToItselfInAnotherPathEntry(t *testing.T) {
	e := setupShim(t)
	otherDir := t.TempDir()
	if err := os.Symlink(filepath.Join(e.shimDir, FileName), filepath.Join(otherDir, "claude")); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"via the symlink": filepath.Join(otherDir, "claude"),
		"directly":        filepath.Join(e.shimDir, FileName),
	} {
		cmd := exec.Command(path, "--version")
		cmd.Dir = e.workDir
		cmd.Env = []string{"PATH=" + otherDir + ":" + e.shimDir + ":" + e.binDir + ":/usr/bin:/bin"}
		out := runWithTimeout(t, cmd)
		if !strings.HasPrefix(out, "claude\n--version") {
			t.Errorf("%s: shim should run the real claude, got %q", name, out)
		}
	}
}

// Two installs of the shim in different directories must not bounce between
// each other.
func TestShim_SkipsAnotherInstalledShim(t *testing.T) {
	e := setupShim(t)
	second := filepath.Join(t.TempDir(), "second")
	if _, err := Install(second, e.awPath, "test"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(e.shimDir, FileName), "--version")
	cmd.Dir = e.workDir
	cmd.Env = []string{"PATH=" + e.shimDir + ":" + second + ":" + e.binDir + ":/usr/bin:/bin"}
	if out := runWithTimeout(t, cmd); !strings.HasPrefix(out, "claude\n--version") {
		t.Errorf("shim should skip the other shim and run the real claude, got %q", out)
	}
}

// runWithTimeout runs cmd and fails the test if it does not finish, so a shim
// that loops shows up as a failure instead of a hung test.
func runWithTimeout(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	c.Dir, c.Env = cmd.Dir, cmd.Env
	out, err := c.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("shim did not finish (looping?): %s", out)
	}
	if err != nil {
		t.Fatalf("shim failed: %v\n%s", err, out)
	}
	return string(out)
}

func TestRender_RejectsRelativeAwPath(t *testing.T) {
	if _, err := Render("aw", "test"); err == nil {
		t.Error("a relative aw path should be rejected")
	}
}

func TestInstall_RefusesForeignFileAndUpdatesOwn(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	foreign := filepath.Join(dir, FileName)
	if err := os.WriteFile(foreign, []byte("#!/bin/sh\necho mine\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(dir, "/usr/local/bin/aw", "1"); err == nil {
		t.Error("Install should refuse to replace a file it did not create")
	}
	if b, _ := os.ReadFile(foreign); string(b) != "#!/bin/sh\necho mine\n" {
		t.Error("the foreign file must be left untouched")
	}

	dir2 := t.TempDir()
	if _, err := Install(dir2, "/usr/local/bin/aw", "1"); err != nil {
		t.Fatal(err)
	}
	path, err := Install(dir2, "/opt/aw/bin/aw", "2")
	if err != nil {
		t.Fatalf("reinstall over its own shim: %v", err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "AW='/opt/aw/bin/aw'") || !strings.Contains(string(b), "(aw 2)") {
		t.Errorf("reinstall should update the shim, got:\n%s", b)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("shim should be executable, mode %v", info.Mode())
	}
}

func TestUninstall(t *testing.T) {
	skipOnWindows(t)
	dir := filepath.Join(t.TempDir(), "recall-shim")
	if removed, err := Uninstall(dir); err != nil || removed {
		t.Errorf("nothing installed: got %v, %v", removed, err)
	}
	if _, err := Install(dir, "/usr/local/bin/aw", "1"); err != nil {
		t.Fatal(err)
	}
	if removed, err := Uninstall(dir); err != nil || !removed {
		t.Fatalf("Uninstall() = %v, %v", removed, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("empty shim dir should be removed, got err=%v", err)
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, FileName), []byte("mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(other); err == nil {
		t.Error("Uninstall should refuse a file it did not create")
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("/a b/it's/aw"); got != `'/a b/it'\''s/aw'` {
		t.Errorf("shellQuote = %s", got)
	}
}

func TestEnsure(t *testing.T) {
	skipOnWindows(t)
	root := t.TempDir()
	awA := fakeBin(t, filepath.Join(root, "a"), "aw")
	awB := fakeBin(t, filepath.Join(root, "b"), "aw")
	dir := filepath.Join(root, "shim")

	// missing: written
	if r, _, err := Ensure(dir, awA, "1"); err != nil || r != Written {
		t.Fatalf("missing shim: got %v, %v; want Written", r, err)
	}
	// up to date: nothing to do
	if r, _, err := Ensure(dir, awA, "1"); err != nil || r != Unchanged {
		t.Fatalf("current shim: got %v, %v; want Unchanged", r, err)
	}
	// same aw, newer version (aw was upgraded): rewritten
	if r, _, err := Ensure(dir, awA, "2"); err != nil || r != Written {
		t.Fatalf("upgrade: got %v, %v; want Written", r, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, FileName)); !strings.Contains(string(b), "(aw 2)") {
		t.Error("upgrade should rewrite the shim")
	}
	// another aw that still exists: kept, and its path reported
	r, other, err := Ensure(dir, awB, "9")
	if err != nil || r != KeptOther || other != awA {
		t.Fatalf("other aw: got %v, %q, %v; want KeptOther, %q", r, other, err, awA)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, FileName)); !strings.Contains(string(b), "AW='"+awA+"'") {
		t.Error("a shim for another live aw must not be taken over")
	}
	// that aw is gone: taken over
	if err := os.Remove(awA); err != nil {
		t.Fatal(err)
	}
	if r, _, err := Ensure(dir, awB, "9"); err != nil || r != Written {
		t.Fatalf("dangling aw: got %v, %v; want Written", r, err)
	}
	// a file aw did not create: refused, left alone
	foreign := filepath.Join(t.TempDir(), "x")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreign, FileName), []byte("#!/bin/sh\necho mine\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Ensure(foreign, awB, "9"); err == nil {
		t.Error("Ensure should refuse a file it did not create")
	}
}

func TestParseShim(t *testing.T) {
	skipOnWindows(t)
	for _, awPath := range []string{"/usr/local/bin/aw", "/a b/it's/aw", "/odd\npath/aw", "/q''q/aw"} {
		script, err := Render(awPath, "1")
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := parseShim(script); !ok || got != awPath {
			t.Errorf("parseShim(Render(%q)) = %q, %v", awPath, got, ok)
		}
	}
	for name, script := range map[string]string{
		"marker in a comment": "#!/bin/sh\n# " + Marker + "\necho mine\n",
		"no AW line":          "#!/bin/sh\n" + Marker + " (aw 1).\n" + shimHeaderEdit + "\necho mine\n",
		"unterminated AW":     "#!/bin/sh\n" + Marker + " (aw 1).\n" + shimHeaderEdit + "\n#\nAW='/x\n",
		"other shebang":       "#!/bin/bash\n" + Marker + " (aw 1).\n" + shimHeaderEdit + "\n#\nAW='/x'\n",
	} {
		if _, ok := parseShim([]byte(script)); ok {
			t.Errorf("%s: taken for a generated shim", name)
		}
	}
}

// A script that only mentions the marker must not be replaced or removed.
func TestMarkerMentionIsNotAShim(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	mine := "#!/bin/sh\n# copied from " + Marker + "\nexec /opt/claude \"$@\"\n"
	if err := os.WriteFile(path, []byte(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Ensure(dir, "/usr/local/bin/aw", "1"); err == nil {
		t.Error("Ensure should refuse it")
	}
	if _, err := Install(dir, "/usr/local/bin/aw", "1"); err == nil {
		t.Error("Install should refuse it")
	}
	if _, err := Uninstall(dir); err == nil {
		t.Error("Uninstall should refuse it")
	}
	if b, _ := os.ReadFile(path); string(b) != mine {
		t.Errorf("the file must be left untouched, got:\n%s", b)
	}
}

// A live aw whose path contains a newline still owns its shim.
func TestEnsure_KeepsOtherAwWithNewlineInPath(t *testing.T) {
	skipOnWindows(t)
	root := t.TempDir()
	other := fakeBin(t, filepath.Join(root, "odd\ndir"), "aw")
	mine := fakeBin(t, filepath.Join(root, "mine"), "aw")
	dir := filepath.Join(root, "shim")
	if _, err := Install(dir, other, "1"); err != nil {
		t.Fatal(err)
	}
	r, got, err := Ensure(dir, mine, "2")
	if err != nil || r != KeptOther || got != other {
		t.Fatalf("got %v, %q, %v; want KeptOther, %q", r, got, err, other)
	}
}

func TestPrependPath(t *testing.T) {
	sep := string(os.PathListSeparator)
	got := PrependPath("/shim", strings.Join([]string{"/usr/bin", "/shim", "", "/shim/", "/bin"}, sep))
	if want := strings.Join([]string{"/shim", "/usr/bin", "/bin"}, sep); got != want {
		t.Errorf("PrependPath = %q, want %q", got, want)
	}
	if got := PrependPath("/shim", ""); got != "/shim" {
		t.Errorf("empty PATH: got %q", got)
	}
}
