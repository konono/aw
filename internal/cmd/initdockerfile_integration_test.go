//go:build integration

package cmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/aw/v4/internal/profile"
)

func integrationRuntime() string {
	if r := os.Getenv("CONTAINER_RUNTIME"); r != "" {
		return r
	}
	if _, err := exec.LookPath("podman"); err == nil {
		return "podman"
	}
	return "docker"
}

// TestIntegration_InitDockerfileBuilds builds the generated scaffold on top of
// the official image and runs a command through the aw entrypoint.
//
//	go test -v -tags integration -timeout 20m ./internal/cmd/ -run TestIntegration_InitDockerfileBuilds
func TestIntegration_InitDockerfileBuilds(t *testing.T) {
	runtime := integrationRuntime()
	for _, osTemplate := range []profile.OSTemplate{profile.OSDebian13, profile.OSUBI9} {
		t.Run(string(osTemplate), func(t *testing.T) {
			p := profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchShell, OS: osTemplate}
			df, _, err := renderInitDockerfile("test", p)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), df, 0644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()

			imageName := "aw-inttest-init-dockerfile:" + string(osTemplate)
			build := exec.CommandContext(ctx, runtime, "build", "-t", imageName, dir)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build failed: %v\n%s", err, out)
			}
			defer func() { _ = exec.Command(runtime, "rmi", "-f", imageName).Run() }()

			out, err := exec.CommandContext(ctx, runtime, "run", "--rm", imageName, "sh", "-c", "id -un && jq --version").CombinedOutput()
			if err != nil {
				t.Fatalf("run failed: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), "agent") || !strings.Contains(string(out), "jq-") {
				t.Errorf("unexpected output:\n%s", out)
			}
		})
	}
}
