package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderOverlayDockerfile_RestoresUser(t *testing.T) {
	df, err := RenderOverlayDockerfile("dev")
	if err != nil {
		t.Fatal(err)
	}
	s := string(df)
	if !strings.Contains(s, "FROM ${AW_OVERLAY_BASE}") {
		t.Errorf("overlay should build FROM the AW_OVERLAY_BASE arg:\n%s", s)
	}
	if !strings.HasSuffix(strings.TrimSpace(s), "USER dev") {
		t.Errorf("overlay should end by restoring USER dev:\n%s", s)
	}
}

func TestRenderOverlayDockerfile_NoUser(t *testing.T) {
	df, err := RenderOverlayDockerfile("")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(df), "\nUSER "); n != 1 {
		t.Errorf("overlay for a base without USER should only contain USER root, got %d USER lines:\n%s", n, df)
	}
}

func TestRenderOverlayDockerfile_RejectsWhitespaceUser(t *testing.T) {
	if _, err := RenderOverlayDockerfile("agent\nRUN evil"); err == nil {
		t.Error("expected an error for a user containing a newline")
	}
}

func TestPrepareOverlayContext_WritesInputs(t *testing.T) {
	dir, cleanup, err := PrepareOverlayContext(OverlayOptions{CACert: []byte("pem"), User: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if got, err := os.ReadFile(filepath.Join(dir, "ca-cert.pem")); err != nil || string(got) != "pem" {
		t.Errorf("ca-cert.pem = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Dockerfile")); err != nil {
		t.Errorf("Dockerfile missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pty-logger-amd64")); err == nil {
		t.Error("pty-logger should not be built without SessionLog")
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("cleanup should remove %s", dir)
	}
}
