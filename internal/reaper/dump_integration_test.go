//go:build integration

package reaper

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIntegration_CollectDump(t *testing.T) {
	runtime := os.Getenv("AW_TEST_RUNTIME")
	if runtime == "" {
		runtime = "podman"
	}
	containerName := os.Getenv("AW_TEST_CONTAINER")
	if containerName == "" {
		t.Skip("AW_TEST_CONTAINER not set; run: podman run --name aw-dump-test alpine sh -c 'echo test && exit 42'")
	}

	dumpPath := collectDump(runtime, containerName, 42, "on_failure")
	if dumpPath == "" {
		t.Fatal("collectDump returned empty path for on_failure with exit 42")
	}
	t.Logf("dump path: %s", dumpPath)
	defer os.RemoveAll(dumpPath)

	for _, name := range []string{"logs.txt", "inspect.json"} {
		path := filepath.Join(dumpPath, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("%s not created: %v", name, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("%s is empty", name)
		}
		t.Logf("%s: %d bytes", name, info.Size())
	}

	noDump := collectDump(runtime, containerName, 42, "never")
	if noDump != "" {
		t.Errorf("collectDump with 'never' should return empty, got: %s", noDump)
		os.RemoveAll(noDump)
	}

	noDump2 := collectDump(runtime, containerName, 0, "on_failure")
	if noDump2 != "" {
		t.Errorf("collectDump with exit 0 + on_failure should return empty, got: %s", noDump2)
		os.RemoveAll(noDump2)
	}
}

// A real runtime's inspect output for a container started with a secret in
// -e must come out redacted and owner-only.
func TestIntegration_CollectDumpRedactsEnv(t *testing.T) {
	runtime := os.Getenv("CONTAINER_RUNTIME")
	if runtime == "" {
		runtime = "podman"
	}
	if _, err := exec.LookPath(runtime); err != nil {
		t.Skipf("%s not found", runtime)
	}
	image := os.Getenv("AW_TEST_DUMP_IMAGE")
	if image == "" {
		image = "debian:trixie-slim"
	}
	const marker = "AW-INTTEST-DUMP-SECRET"
	name := fmt.Sprintf("aw-inttest-dump-%d", time.Now().UnixNano())
	out, err := exec.Command(runtime, "run", "--name", name, "-e", "AW_TEST_SECRET="+marker,
		"--entrypoint", "sh", image, "-c", "exit 42").CombinedOutput()
	t.Cleanup(func() { _ = exec.Command(runtime, "rm", "-f", name).Run() })
	if err != nil && !strings.Contains(err.Error(), "exit status 42") {
		t.Fatalf("running container: %v\n%s", err, out)
	}

	reaperDirOverride = t.TempDir()
	t.Cleanup(func() { reaperDirOverride = "" })
	dir := collectDump(runtime, name, 42, "on_failure")
	if dir == "" {
		t.Fatal("collectDump returned no dump")
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("dump dir mode = %o, want 700", info.Mode().Perm())
	}
	path := filepath.Join(dir, "inspect.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), marker) {
		t.Errorf("inspect.json holds the secret")
	}
	if !strings.Contains(string(data), "AW_TEST_SECRET=\\u003credacted\\u003e") {
		t.Errorf("inspect.json lacks the redacted variable:\n%.2000s", data)
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm() != 0o600 {
		t.Errorf("inspect.json mode = %o, want 600", fi.Mode().Perm())
	}
}
