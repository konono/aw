//go:build integration

package image

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/aw/v4/internal/docker"
)

// TestIntegration_CommitRestoresImageEnv commits a container started with
// runtime variables, as aw save and the aw build snapshot do, and checks that
// the image gets the base image's environment back exactly and that no
// runtime value is left in its config, history or archive.
//
//	go test -v -tags integration -timeout 15m ./internal/image/ -run TestIntegration_CommitRestoresImageEnv
func TestIntegration_CommitRestoresImageEnv(t *testing.T) {
	runtime := detectRuntime()
	const marker = "AW-RUNTIME-SECRET-MARKER"

	baseDir := t.TempDir()
	dockerfile := "FROM docker.io/library/debian:trixie-slim\n" +
		`ENV OVER="image value" EMPTYIMG="" TRICKY="sp ace \"dq\" 'sq' back\\slash eq=al \$dollar #hash"` + "\n"
	if err := os.WriteFile(filepath.Join(baseDir, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		t.Fatal(err)
	}
	base := "aw-inttest-commitenv-base"
	buildImage(t, runtime, base, baseDir, nil)
	t.Cleanup(func() { removeImage(runtime, base) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	baseEnv := imageEnv(ctx, t, runtime, base)
	if !strings.Contains(baseEnv["TRICKY"], `"dq"`) {
		t.Fatalf("unexpected base image env: %q", baseEnv)
	}

	c := docker.NewShellClient(runtime)
	id, err := c.RunOneShot(ctx, docker.RunConfig{
		ImageName: base,
		Command:   []string{"true"},
		EnvVars:   map[string]string{"SECRET": marker, "OVER": marker, "EMPTYIMG": marker, "TRICKY": marker},
	})
	t.Cleanup(func() { removeContainer(runtime, id) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	env, err := c.InspectCommitEnv(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := docker.EnvRestoreChanges(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved := "aw-inttest-commitenv-saved"
	if err := c.Commit(ctx, id, saved, changes); err != nil {
		t.Fatalf("commit: %v", err)
	}
	t.Cleanup(func() { removeImage(runtime, saved) })

	got := imageEnv(ctx, t, runtime, saved)
	for key, want := range map[string]string{
		"SECRET":   "",
		"OVER":     "image value",
		"EMPTYIMG": "",
		"TRICKY":   baseEnv["TRICKY"],
		"PATH":     baseEnv["PATH"],
	} {
		if v, ok := got[key]; !ok || v != want {
			t.Errorf("%s = %q (present %v), want %q", key, v, ok, want)
		}
	}

	history, err := exec.CommandContext(ctx, runtime, "history", "--no-trunc", saved).CombinedOutput()
	if err != nil {
		t.Fatalf("history: %v\n%s", err, history)
	}
	if bytes.Contains(history, []byte(marker)) {
		t.Errorf("runtime value in the image history:\n%s", history)
	}
	archive := filepath.Join(t.TempDir(), "saved.tar")
	if out, err := exec.CommandContext(ctx, runtime, "save", "-o", archive, saved).CombinedOutput(); err != nil {
		t.Fatalf("save: %v\n%s", err, out)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(marker)) {
		t.Error("runtime value in the saved image archive")
	}
}

func imageEnv(ctx context.Context, t *testing.T, runtime, image string) map[string]string {
	t.Helper()
	out, err := exec.CommandContext(ctx, runtime, "image", "inspect", "--format", "{{json .Config.Env}}", image).Output()
	if err != nil {
		t.Fatalf("inspect %s: %v", image, err)
	}
	var list []string
	if err := json.Unmarshal(out, &list); err != nil {
		t.Fatalf("parse env of %s: %v\n%s", image, err, out)
	}
	m := make(map[string]string, len(list))
	for _, kv := range list {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}
