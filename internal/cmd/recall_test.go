package cmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/konono/aw/v4/internal/recallshim"
)

type recallFixture struct {
	env      recallEnv
	vars     map[string]string
	stderr   *bytes.Buffer
	home     string
	bin      string
	awPath   string
	execArgv []string
	execEnv  []string
	execed   bool
}

func writeExe(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// newRecallFixture has recall and claude in one bin directory and an aw
// binary elsewhere; exec is recorded instead of run.
func newRecallFixture(t *testing.T) *recallFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("aw recall is not supported on Windows")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	writeExe(t, bin, "recall")
	writeExe(t, bin, "claude")
	f := &recallFixture{
		vars:   map[string]string{"PATH": bin + ":/usr/bin"},
		stderr: &bytes.Buffer{},
		home:   filepath.Join(root, "home"),
		bin:    bin,
		awPath: writeExe(t, filepath.Join(root, "aw-bin"), "aw"),
	}
	lookPath := func(name string) (string, error) {
		if strings.Contains(name, "/") {
			if _, err := os.Stat(name); err != nil {
				return "", err
			}
			return name, nil
		}
		for _, d := range filepath.SplitList(f.vars["PATH"]) {
			if p := filepath.Join(d, name); isExec(p) {
				return p, nil
			}
		}
		return "", exec.ErrNotFound
	}
	f.env = recallEnv{
		goos:     "linux",
		home:     f.home,
		getenv:   func(k string) string { return f.vars[k] },
		lookPath: lookPath,
		awPath:   func() (string, error) { return f.awPath, nil },
		exec: func(argv0 string, argv, envv []string) error {
			f.execed, f.execArgv, f.execEnv = true, argv, envv
			return nil
		},
		environ: func() []string { return []string{"PATH=" + f.vars["PATH"], "HOME=" + f.home} },
		stderr:  f.stderr,
	}
	return f
}

func isExec(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}

func (f *recallFixture) envValue(key string) string {
	for _, kv := range f.execEnv {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

func TestRunRecall_ExecsRecallWithShimFirstOnPath(t *testing.T) {
	f := newRecallFixture(t)
	if err := runRecall(f.env, []string{"--all", "search", "x y"}); err != nil {
		t.Fatalf("runRecall: %v", err)
	}
	if !f.execed {
		t.Fatal("recall was not started")
	}
	if want := []string{filepath.Join(f.bin, "recall"), "--all", "search", "x y"}; strings.Join(f.execArgv, "|") != strings.Join(want, "|") {
		t.Errorf("argv = %q, want %q", f.execArgv, want)
	}
	shimDir := recallshim.DefaultDir(f.home)
	if got := f.envValue("PATH"); !strings.HasPrefix(got, shimDir+":") {
		t.Errorf("PATH = %q, want the shim dir first", got)
	}
	if n := strings.Count(strings.Join(f.execEnv, "\n"), "PATH="); n != 1 {
		t.Errorf("PATH set %d times in the environment", n)
	}
	b, err := os.ReadFile(filepath.Join(shimDir, recallshim.FileName))
	if err != nil || !strings.Contains(string(b), "AW='"+f.awPath+"'") {
		t.Errorf("shim should be written for this aw: %v\n%s", err, b)
	}
	if !strings.Contains(f.stderr.String(), "wrote the claude shim") {
		t.Errorf("first run should say it wrote the shim, got %q", f.stderr.String())
	}

	// second run: nothing to report
	f.stderr.Reset()
	if err := runRecall(f.env, nil); err != nil {
		t.Fatal(err)
	}
	if f.stderr.Len() != 0 {
		t.Errorf("an up-to-date setup should be silent, got %q", f.stderr.String())
	}
}

func TestRunRecall_RecallMissing(t *testing.T) {
	f := newRecallFixture(t)
	f.vars["PATH"] = t.TempDir()
	err := runRecall(f.env, nil)
	var exitErr ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 127 {
		t.Fatalf("got %v, want exit 127", err)
	}
	if !strings.Contains(f.stderr.String(), recallInstallURL) {
		t.Errorf("should point at the install page, got %q", f.stderr.String())
	}
	if f.execed {
		t.Error("nothing should be started")
	}
	if _, err := os.Stat(recallshim.DefaultDir(f.home)); !os.IsNotExist(err) {
		t.Errorf("no shim should be written when recall is missing, got err=%v", err)
	}
}

func TestRunRecall_RecallBinOverride(t *testing.T) {
	f := newRecallFixture(t)
	custom := writeExe(t, t.TempDir(), "my-recall")
	f.vars["AW_RECALL_BIN"] = custom
	if err := runRecall(f.env, nil); err != nil {
		t.Fatal(err)
	}
	if f.execArgv[0] != custom {
		t.Errorf("argv[0] = %q, want %q", f.execArgv[0], custom)
	}

	f.execed = false
	f.stderr.Reset()
	f.vars["AW_RECALL_BIN"] = filepath.Join(t.TempDir(), "missing")
	err := runRecall(f.env, nil)
	var exitErr ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 127 {
		t.Fatalf("a missing AW_RECALL_BIN: got %v, want exit 127", err)
	}
	if !strings.Contains(f.stderr.String(), "AW_RECALL_BIN") || f.execed {
		t.Errorf("want a message about AW_RECALL_BIN and nothing started, got execed=%v stderr=%q", f.execed, f.stderr.String())
	}
}

func TestRunRecall_NoHostClaudeIsANote(t *testing.T) {
	f := newRecallFixture(t)
	if err := os.Remove(filepath.Join(f.bin, "claude")); err != nil {
		t.Fatal(err)
	}
	if err := runRecall(f.env, nil); err != nil {
		t.Fatalf("a missing host claude should not stop recall: %v", err)
	}
	if !f.execed || !strings.Contains(f.stderr.String(), "no claude on PATH") {
		t.Errorf("want recall started with a note, got execed=%v stderr=%q", f.execed, f.stderr.String())
	}
}

func TestRunRecall_NoHostClaudePerMode(t *testing.T) {
	for mode, want := range map[string]string{
		"":          "sessions resume in aw",
		"container": "sessions resume in aw",
		"auto":      "without an aw config",
		"host":      "resuming a session will fail",
	} {
		f := newRecallFixture(t)
		if err := os.Remove(filepath.Join(f.bin, "claude")); err != nil {
			t.Fatal(err)
		}
		f.vars["AW_RECALL_MODE"] = mode
		if err := runRecall(f.env, nil); err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("mode %q: stderr = %q, want it to mention %q", mode, f.stderr.String(), want)
		}
	}
}

func TestRunRecall_KeepsShimOfAnotherAw(t *testing.T) {
	f := newRecallFixture(t)
	other := writeExe(t, t.TempDir(), "aw")
	if _, err := recallshim.Install(recallshim.DefaultDir(f.home), other, "1"); err != nil {
		t.Fatal(err)
	}
	if err := runRecall(f.env, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.stderr.String(), "aw recall-shim install") {
		t.Errorf("should say how to switch the shim, got %q", f.stderr.String())
	}
	b, _ := os.ReadFile(filepath.Join(recallshim.DefaultDir(f.home), recallshim.FileName))
	if !strings.Contains(string(b), "AW='"+other+"'") {
		t.Error("the other aw's shim must be kept")
	}
}

func TestRunRecall_ForeignClaudeInShimDir(t *testing.T) {
	f := newRecallFixture(t)
	writeExe(t, recallshim.DefaultDir(f.home), recallshim.FileName)
	if err := runRecall(f.env, nil); err == nil {
		t.Error("a claude aw did not create in the shim dir should stop aw recall")
	}
	if f.execed {
		t.Error("recall must not start without the shim")
	}
}

func TestRunRecall_Windows(t *testing.T) {
	f := newRecallFixture(t)
	f.env.goos = "windows"
	if err := runRecall(f.env, nil); err == nil || !strings.Contains(err.Error(), "Windows") {
		t.Errorf("got %v, want a Windows error", err)
	}
}

func TestSetEnv(t *testing.T) {
	got := setEnv([]string{"A=1", "PATH=/x", "PATHEXT=y", "PATH=/z"}, "PATH", "/new")
	want := []string{"A=1", "PATHEXT=y", "PATH=/new"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("setEnv = %q, want %q", got, want)
	}
}
