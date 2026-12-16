//go:build integration

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/aw/v4/internal/docker"
)

// TestIntegration_SaveRuntimeEnv runs the real aw save path against a real
// container started with a secret in -e. Where the image store keeps the
// container's original config (Docker's classic store), the save must stop
// before committing because go test has no terminal to confirm on. Elsewhere
// it saves without asking and the saved archive does not hold the secret.
func TestIntegration_SaveRuntimeEnv(t *testing.T) {
	runtime := integrationRuntime()
	if _, err := exec.LookPath(runtime); err != nil {
		t.Skipf("%s not found", runtime)
	}
	const marker = "AW-INTTEST-SAVE-SECRET"
	const profileName = "claude-dev"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	workspace := newSaveWorkspace(t, profileName)
	cfgPath := filepath.Join(workspace, ".aw.yml")
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	name := fmt.Sprintf("aw-%s-inttest-%d", profileName, time.Now().UnixNano())
	out, err := exec.CommandContext(ctx, runtime, "run", "-d", "--name", name,
		"-e", "HOST_WORKSPACE="+workspace, "-e", "API_KEY="+marker,
		"--entrypoint", "sleep", "docker.io/library/debian:trixie-slim", "600").CombinedOutput()
	t.Cleanup(func() { _ = exec.Command(runtime, "rm", "-f", name).Run() })
	if err != nil {
		t.Fatalf("starting container: %v\n%s", err, out)
	}

	client := docker.NewShellClient(runtime)
	containerd, storeErr := client.ContainerdImageStore(ctx)
	t.Logf("runtime %s: containerd image store = %v (err=%v)", runtime, containerd, storeErr)

	imageName := fmt.Sprintf("aw-save:inttest-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command(runtime, "rmi", "-f", imageName).Run() })
	entry := &containerEntry{ContainerInfo: docker.ContainerInfo{Name: name}, Runtime: runtime}
	err = saveSelectedContainer(ctx, client, entry, profileName, imageName)

	if storeErr != nil || !containerd {
		if err == nil || !strings.Contains(err.Error(), "not a terminal") {
			t.Fatalf("save error = %v, want a refusal for lack of confirmation", err)
		}
		if exec.Command(runtime, "image", "inspect", imageName).Run() == nil {
			t.Error("an image was created")
		}
		after, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, before) {
			t.Errorf("config changed:\n%s", after)
		}
		return
	}

	if err != nil {
		t.Fatalf("save: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "saved.tar")
	if out, err := exec.CommandContext(ctx, runtime, "save", "-o", archive, imageName).CombinedOutput(); err != nil {
		t.Fatalf("save archive: %v\n%s", err, out)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(marker)) {
		t.Error("runtime value in the saved image archive")
	}
}
