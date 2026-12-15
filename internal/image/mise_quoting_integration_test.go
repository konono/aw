//go:build integration

package image

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/profile"
)

// TestIntegration_MiseWorkspaceQuoting launches a workspace whose path has a
// space and a command substitution in it. The entrypoint passes that path to
// mise through a string bash re-parses, so it must stay one quoted word.
//
//	go test -v -tags integration -timeout 15m ./internal/image/ -run TestIntegration_MiseWorkspaceQuoting
func TestIntegration_MiseWorkspaceQuoting(t *testing.T) {
	runtime := detectRuntime()

	cenv := containerenv.Default()
	buildDir, cleanup, err := PrepareBuildContext("", profile.OSDebian13, cenv)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	imageName := "aw-inttest-mise-quoting"
	buildImage(t, runtime, imageName, buildDir, toolBuildArgs(""))
	t.Cleanup(func() { removeImage(runtime, imageName) })

	wsDir := t.TempDir()
	if err := os.Chmod(wsDir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "mise.toml"), []byte("[env]\nAW_QUOTING_TEST = \"trusted\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := "/tmp/aw ws $(touch /tmp/aw-quoting-pwned)"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, runtime, "run", "--rm",
		"-v", wsDir+":"+ws, "-w", ws, "-e", "HOST_WORKSPACE="+ws,
		imageName, "bash", "-lc",
		`test ! -e /tmp/aw-quoting-pwned || echo PWNED; printf 'trusted=%s\n' "$MISE_TRUSTED_CONFIG_PATHS"; mise env | grep -q AW_QUOTING_TEST && echo env-ok`).CombinedOutput()
	got := string(out)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, got)
	}
	if hasLine(got, "PWNED") {
		t.Errorf("the workspace path was executed as a command:\n%s", got)
	}
	if !hasLine(got, "trusted="+ws) {
		t.Errorf("MISE_TRUSTED_CONFIG_PATHS should be the whole workspace path:\n%s", got)
	}
	if !hasLine(got, "env-ok") {
		t.Errorf("mise should trust and load the workspace config:\n%s", got)
	}

	t.Run("ZellijSocketDir", func(t *testing.T) {
		// ZELLIJ_SOCKET_DIR from the host goes into the env file every shell
		// sources; it must come back unchanged and never run.
		dir := "/tmp/z dir $(touch /tmp/aw-zellij-pwned)"
		out, err := exec.CommandContext(ctx, runtime, "run", "--rm", "-e", "ZELLIJ_SOCKET_DIR="+dir,
			imageName, "bash", "-lc",
			`test ! -e /tmp/aw-zellij-pwned || echo PWNED; printf 'zellij=%s\n' "$ZELLIJ_SOCKET_DIR"`).CombinedOutput()
		got := string(out)
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if hasLine(got, "PWNED") {
			t.Errorf("ZELLIJ_SOCKET_DIR was executed as a command:\n%s", got)
		}
		if !hasLine(got, "zellij="+dir) {
			t.Errorf("ZELLIJ_SOCKET_DIR should come back unchanged:\n%s", got)
		}
	})
}

// hasLine reports whether out has a line equal to want, ignoring surrounding
// space. The entrypoint echoes the command first, so substrings would match it.
func hasLine(out, want string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}
