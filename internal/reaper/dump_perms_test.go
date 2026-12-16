//go:build !windows

package reaper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const dumpSecret = "AW-DUMP-SECRET-MARKER"

func permissiveUmask(t *testing.T) {
	t.Helper()
	old := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(old) })
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s mode = %o, want %o", path, got, want)
	}
}

func TestProtectDumps_CreatesPrivateRoot(t *testing.T) {
	permissiveUmask(t)
	root := filepath.Join(t.TempDir(), "reaper", "dumps")
	if err := protectDumps(root); err != nil {
		t.Fatal(err)
	}
	assertMode(t, root, 0o700)

	dir := filepath.Join(root, "dump")
	if err := makePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	assertMode(t, dir, 0o700)
	file := filepath.Join(dir, "logs.txt")
	if err := writePrivateFile(file, []byte("x")); err != nil {
		t.Fatal(err)
	}
	assertMode(t, file, 0o600)
}

func TestProtectDumps_FixesExistingDumps(t *testing.T) {
	permissiveUmask(t)
	root := filepath.Join(t.TempDir(), "dumps")
	dir := filepath.Join(root, "2026-01-01T00-00-00-aw-old")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "inspect.json")
	if err := os.WriteFile(file, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := protectDumps(root); err != nil {
		t.Fatal(err)
	}
	assertMode(t, root, 0o700)
	assertMode(t, dir, 0o700)
	assertMode(t, file, 0o600)
}

func TestProtectDumps_LeavesSymlinkTargetsAlone(t *testing.T) {
	outside := t.TempDir()
	outsideDir := filepath.Join(outside, "dir")
	outsideFile := filepath.Join(outside, "file")
	if err := os.Mkdir(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outsideFile, 0o644); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(t.TempDir(), "dumps")
	dump := filepath.Join(root, "dump")
	if err := os.MkdirAll(dump, 0o700); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		filepath.Join(root, "linked-dir"):  outsideDir,
		filepath.Join(dump, "linked-file"): outsideFile,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	if err := protectDumps(root); err != nil {
		t.Fatal(err)
	}
	assertMode(t, outsideDir, 0o755)
	assertMode(t, outsideFile, 0o644)

	t.Run("a symlinked root is refused", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "dumps")
		if err := os.Symlink(outsideDir, link); err != nil {
			t.Fatal(err)
		}
		if err := protectDumps(link); err == nil {
			t.Error("expected an error for a symlinked dumps root")
		}
		assertMode(t, outsideDir, 0o755)
	})
}

func TestWritePrivateFile_RefusesExistingPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "inspect.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateFile(link, []byte("new")); err == nil {
		t.Error("expected writing through a symlink to fail")
	}
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Errorf("symlink target was overwritten: %q", data)
	}
}

func TestCollectDump_UnsafeRootWritesNothing(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	reaperDirOverride = filepath.Join(base, "reaper")
	t.Cleanup(func() { reaperDirOverride = "" })
	if err := os.Mkdir(reaperDirOverride, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, DumpDir()); err != nil {
		t.Fatal(err)
	}

	if got := collectDump("false", "aw-test", 1, "always"); got != "" {
		t.Errorf("collectDump() = %q, want no dump", got)
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("wrote into the symlink target: %v", entries)
	}
}

func TestRedactInspect(t *testing.T) {
	in := `[{"Id":"abc","Config":{"Env":["PATH=/usr/bin","API_KEY=` + dumpSecret + `","` + dumpSecret + `"],` +
		`"CreateCommand":["podman","run","-e","API_KEY=` + dumpSecret + `"],"Image":"img"}}]`
	out, err := redactInspect([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, dumpSecret) {
		t.Errorf("redacted output still has the secret:\n%s", s)
	}
	for _, want := range []string{`"PATH=\u003credacted\u003e"`, `"API_KEY=\u003credacted\u003e"`, `"Id": "abc"`, `"Image": "img"`} {
		if !strings.Contains(s, want) {
			t.Errorf("redacted output lacks %s:\n%s", want, s)
		}
	}
}

func TestWriteDumpItems_RedactFailureWritesNoRawOutput(t *testing.T) {
	dir := t.TempDir()
	items := []dumpItem{
		{
			filename: "inspect.json",
			collect: func(context.Context) ([]byte, error) {
				return []byte(`not json ` + dumpSecret), nil
			},
			redact: redactInspect,
		},
		{
			filename: "env-entry.json",
			collect: func(context.Context) ([]byte, error) {
				return []byte(`[{"Config":{"Env":[42,"K=` + dumpSecret + `"]}}]`), nil
			},
			redact: redactInspect,
		},
		{
			filename: "env-string.json",
			collect: func(context.Context) ([]byte, error) {
				return []byte(`[{"Config":{"Env":"API_KEY=` + dumpSecret + `"}}]`), nil
			},
			redact: redactInspect,
		},
		{
			filename: "env-object.json",
			collect: func(context.Context) ([]byte, error) {
				return []byte(`[{"Config":{"Env":{"API_KEY":"` + dumpSecret + `"}}}]`), nil
			},
			redact: redactInspect,
		},
		{
			filename: "config-string.json",
			collect: func(context.Context) ([]byte, error) {
				return []byte(`[{"Config":"API_KEY=` + dumpSecret + `"}]`), nil
			},
			redact: redactInspect,
		},
		{
			filename: "failed.txt",
			collect: func(context.Context) ([]byte, error) {
				return []byte(dumpSecret), errors.New("exit status 1")
			},
		},
	}
	writeDumpItems(dir, items)
	for _, it := range items {
		data, err := os.ReadFile(filepath.Join(dir, it.filename))
		if err != nil {
			t.Fatalf("%s: %v", it.filename, err)
		}
		if strings.Contains(string(data), dumpSecret) {
			t.Errorf("%s holds raw output: %q", it.filename, data)
		}
		if it.redact != nil && !strings.HasPrefix(string(data), "(not saved:") {
			t.Errorf("%s should hold only the placeholder: %q", it.filename, data)
		}
		assertMode(t, filepath.Join(dir, it.filename), 0o600)
	}
}

func TestRedactInspect_AllowsMissingConfigAndEnv(t *testing.T) {
	for _, in := range []string{
		`[{"Id":"a"}]`,
		`[{"Id":"a","Config":null}]`,
		`[{"Id":"a","Config":{}}]`,
		`[{"Id":"a","Config":{"Env":null}}]`,
		`[]`,
	} {
		out, err := redactInspect([]byte(in))
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if !strings.Contains(string(out), "[") {
			t.Errorf("%s: unexpected output %q", in, out)
		}
	}
}
