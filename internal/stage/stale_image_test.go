package stage

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/version"
)

func TestStaleOfficialImageVersion(t *testing.T) {
	tests := []struct {
		name  string
		image string
		want  string
	}{
		{"older official", "ghcr.io/konono/aw-claude:6.0.1-debian12", "6.0.1"},
		{"older official with arch", "ghcr.io/konono/aw-codex:7.1.1-debian13-arm64", "7.1.1"},
		{"older official with v prefix", "ghcr.io/konono/aw-claude:v7.1.0-ubi9", "7.1.0"},
		{"same version", "ghcr.io/konono/aw-claude:7.2.0-debian13", ""},
		{"newer version", "ghcr.io/konono/aw-claude:8.0.0-debian13", ""},
		{"version-less latest", "ghcr.io/konono/aw-claude:latest", ""},
		{"version-less os tag", "ghcr.io/konono/aw-claude:debian13", ""},
		{"version without os", "ghcr.io/konono/aw-claude:6.0.1", ""},
		{"aw build snapshot", "aw-build:claude-a1b2c3d4", ""},
		{"custom local image", "trimetry-bench:latest", ""},
		{"other registry, same tag shape", "ghcr.io/myorg/aw-claude:6.0.1-debian12", ""},
		{"nested path under official registry", "ghcr.io/konono/aw-claude/extra:6.0.1-debian12", ""},
		{"non-aw image in official registry", "ghcr.io/konono/panecom:6.0.1-debian12", ""},
		{"tag with digest", "ghcr.io/konono/aw-claude:6.0.1-debian12@sha256:0000000000000000000000000000000000000000000000000000000000000000", ""},
		{"extra suffix after arch", "ghcr.io/konono/aw-claude:6.0.1-debian13-arm64-extra", ""},
		{"unknown os", "ghcr.io/konono/aw-claude:6.0.1-alpine", ""},
		{"unknown arch", "ghcr.io/konono/aw-claude:6.0.1-debian13-s390x", ""},
		{"digest only", "ghcr.io/konono/aw-claude@sha256:0000000000000000000000000000000000000000000000000000000000000000", ""},
		{"invalid reference", "Not A Valid:Ref", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := staleOfficialImageVersion(tt.image, "7.2.0"); got != tt.want {
				t.Errorf("staleOfficialImageVersion(%q) = %q, want %q", tt.image, got, tt.want)
			}
		})
	}
}

func TestStaleOfficialImageVersion_UnparsableCurrent(t *testing.T) {
	if got := staleOfficialImageVersion("ghcr.io/konono/aw-claude:6.0.1-debian12", "dev"); got != "" {
		t.Errorf("got %q, want no warning for a non-semver aw version", got)
	}
}

func TestStaleOfficialImageWarning(t *testing.T) {
	msg := staleOfficialImageWarning("claude", "ghcr.io/konono/aw-claude:6.0.1-debian12", "7.2.0")
	for _, want := range []string{"Warning:", "'claude'", "6.0.1", "7.2.0", "Remove 'image:'"} {
		if !strings.Contains(msg, want) {
			t.Errorf("warning %q does not contain %q", msg, want)
		}
	}
	if strings.Contains(msg, "aw build") {
		t.Errorf("warning %q suggests aw build, which keeps the pinned image", msg)
	}
	if msg := staleOfficialImageWarning("claude", "ghcr.io/konono/aw-claude:7.2.0-debian13", "7.2.0"); msg != "" {
		t.Errorf("warning for current image = %q, want empty", msg)
	}
}

// captureStderr runs fn with os.Stderr redirected and returns what was written.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	defer func() { os.Stderr = orig }()
	fn()
	_ = w.Close()
	os.Stderr = orig
	return <-done
}

func runPinnedImageStage(t *testing.T, warn bool, dc *mockDockerClient, profileName, image string) string {
	t.Helper()
	s := &DockerStage{
		DockerClient:   dc,
		ConfigSyncer:   &mockConfigSyncer{},
		MountBuilder:   &mockMountBuilder{},
		WarnStaleImage: warn,
	}
	ec := &pipeline.ExecutionContext{
		ProfileName: profileName,
		Profile: profile.Profile{
			Environment: profile.EnvironmentContainer,
			Launch:      profile.LaunchShell,
			Image:       image,
		},
		HomeDir: t.TempDir(),
		WorkDir: t.TempDir(),
	}
	return captureStderr(t, func() {
		if err := s.Run(context.Background(), ec); err != nil {
			t.Errorf("Run() error: %v", err)
		}
	})
}

const oldOfficialImage = "ghcr.io/konono/aw-claude:6.0.1-debian12"

func TestDockerStage_WarnsWhenLaunchedProfilePinsOldOfficialImage(t *testing.T) {
	out := runPinnedImageStage(t, true, &mockDockerClient{available: true, imageExists: true}, "claude", oldOfficialImage)
	if !strings.Contains(out, "older than aw "+version.Version) {
		t.Errorf("stderr = %q, want a stale official image warning", out)
	}
}

func TestDockerStage_NoWarningWhenDisabled(t *testing.T) {
	out := runPinnedImageStage(t, false, &mockDockerClient{available: true, imageExists: true}, "claude", oldOfficialImage)
	if strings.Contains(out, "older than aw") {
		t.Errorf("stderr = %q, want no warning when WarnStaleImage is off (aw build / aw auth)", out)
	}
}

func TestDockerStage_NoWarningForCustomPinnedImage(t *testing.T) {
	out := runPinnedImageStage(t, true, &mockDockerClient{available: true, imageExists: true}, "bench", "trimetry-bench:latest")
	if strings.Contains(out, "older than aw") {
		t.Errorf("stderr = %q, want no stale image warning for a custom image", out)
	}
}

// When the pinned image cannot be used, aw falls back to another image, so a
// warning about the pinned one would be misleading.
func TestDockerStage_NoWarningWhenPinnedImageFallsBack(t *testing.T) {
	dc := &mockDockerClient{available: true, imageExists: false}
	out := runPinnedImageStage(t, true, dc, "claude", oldOfficialImage)
	if strings.Contains(out, "older than aw") {
		t.Errorf("stderr = %q, want no stale image warning after falling back", out)
	}
	if !strings.Contains(out, "is unavailable") {
		t.Errorf("stderr = %q, want the fallback path to be exercised", out)
	}
}
