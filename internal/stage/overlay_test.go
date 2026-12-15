package stage

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
)

// runCustomDockerfile runs DockerStage for a profile built from a custom
// Dockerfile, after mutate adjusts the profile.
func runCustomDockerfile(t *testing.T, dc *mockDockerClient, mutate func(p *profile.Profile, homeDir string)) (image string) {
	t.Helper()
	homeDir := t.TempDir()
	dockerfileDir := filepath.Join(homeDir, "docker")
	if err := os.MkdirAll(dockerfileDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dockerfileDir, "Dockerfile"), []byte("FROM ghcr.io/konono/aw-claude:debian13\n"), 0644); err != nil {
		t.Fatal(err)
	}
	p := profile.Profile{
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchClaude,
		Dockerfile:  filepath.Join(dockerfileDir, "Dockerfile"),
	}
	if mutate != nil {
		mutate(&p, homeDir)
	}
	s := &DockerStage{DockerClient: dc, ConfigSyncer: &mockConfigSyncer{}, MountBuilder: &mockMountBuilder{}}
	ec := &pipeline.ExecutionContext{Profile: p, HomeDir: homeDir, WorkDir: t.TempDir(), OrigWorkDir: t.TempDir()}
	if err := s.Run(context.Background(), ec); err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	return ec.DockerImage
}

func writeCert(t *testing.T, dir string) (path string, data []byte) {
	t.Helper()
	data = []byte("-----BEGIN CERTIFICATE-----\ntest\n-----END CERTIFICATE-----\n")
	path = filepath.Join(dir, "corp-ca.pem")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	return path, data
}

func TestCustomDockerfile_NoOverlayWithoutSettings(t *testing.T) {
	dc := &mockDockerClient{available: true}
	img := runCustomDockerfile(t, dc, nil)

	if len(dc.builds) != 1 {
		t.Fatalf("builds = %d, want 1 (no overlay)", len(dc.builds))
	}
	if img != dc.builds[0].imageName {
		t.Errorf("run image = %q, want base image %q", img, dc.builds[0].imageName)
	}
}

func TestCustomDockerfile_OverlayAppliesCACert(t *testing.T) {
	dc := &mockDockerClient{available: true, imageUser: "agent"}
	var cert []byte
	img := runCustomDockerfile(t, dc, func(p *profile.Profile, homeDir string) {
		p.CACert, cert = writeCert(t, homeDir)
	})

	if len(dc.builds) != 2 {
		t.Fatalf("builds = %d, want 2 (base + overlay)", len(dc.builds))
	}
	base, overlay := dc.builds[0], dc.builds[1]
	if overlay.buildArgs["AW_OVERLAY_BASE"] != base.imageName {
		t.Errorf("AW_OVERLAY_BASE = %q, want %q", overlay.buildArgs["AW_OVERLAY_BASE"], base.imageName)
	}
	if got := string(overlay.contextFiles["ca-cert.pem"]); got != string(cert) {
		t.Errorf("overlay ca-cert.pem = %q, want %q", got, cert)
	}
	df := string(overlay.contextFiles["Dockerfile"])
	for _, want := range []string{"update-ca-certificates", "update-ca-trust", "USER agent"} {
		if !strings.Contains(df, want) {
			t.Errorf("overlay Dockerfile missing %q:\n%s", want, df)
		}
	}
	if img != overlay.imageName {
		t.Errorf("run image = %q, want overlay image %q", img, overlay.imageName)
	}
	// Dockerfiles written for earlier versions COPY ca-cert.pem themselves.
	if _, ok := base.contextFiles["ca-cert.pem"]; !ok {
		t.Error("base build context should still contain ca-cert.pem for existing Dockerfiles")
	}
}

func TestCustomDockerfile_OverlayBakesPackages(t *testing.T) {
	dc := &mockDockerClient{available: true, imageUser: "agent"}
	runCustomDockerfile(t, dc, func(p *profile.Profile, _ string) {
		p.Packages = []string{"jq", "ripgrep"}
	})

	if len(dc.builds) != 2 {
		t.Fatalf("builds = %d, want 2 (base + overlay)", len(dc.builds))
	}
	if _, ok := dc.builds[0].buildArgs["AW_EXTRA_PACKAGES"]; ok {
		t.Error("base build should not get AW_EXTRA_PACKAGES")
	}
	if got := dc.builds[1].buildArgs["AW_EXTRA_PACKAGES"]; got != "jq ripgrep" {
		t.Errorf("overlay AW_EXTRA_PACKAGES = %q, want %q", got, "jq ripgrep")
	}
	if _, ok := dc.builds[1].contextFiles["ca-cert.pem"]; ok {
		t.Error("overlay should not contain ca-cert.pem without ca_cert")
	}
}

func TestCustomDockerfile_OverlayKeepsRootWhenBaseHasNoUser(t *testing.T) {
	dc := &mockDockerClient{available: true, imageUser: ""}
	runCustomDockerfile(t, dc, func(p *profile.Profile, _ string) {
		p.Packages = []string{"jq"}
	})

	df := string(dc.builds[1].contextFiles["Dockerfile"])
	if strings.Count(df, "USER ") != 1 || !strings.Contains(df, "USER root") {
		t.Errorf("overlay should only switch to root when the base has no USER:\n%s", df)
	}
}

func TestCustomDockerfile_OverlayTagChangesWithInputs(t *testing.T) {
	tag := func(pkgs []string) string {
		dc := &mockDockerClient{available: true, imageUser: "agent"}
		runCustomDockerfile(t, dc, func(p *profile.Profile, _ string) { p.Packages = pkgs })
		return dc.builds[1].imageName
	}
	a, b, a2 := tag([]string{"jq"}), tag([]string{"ripgrep"}), tag([]string{"jq"})
	if a == b {
		t.Errorf("overlay tag should differ by packages, both %q", a)
	}
	if a != a2 {
		t.Errorf("overlay tag should be stable for the same inputs: %q vs %q", a, a2)
	}
	if !strings.HasPrefix(a, defaultImageName+":") || len(a) != len(defaultImageName)+1+12 {
		t.Errorf("overlay tag %q should be %s:<12 hex>", a, defaultImageName)
	}
}

func TestCustomDockerfile_OverlayInstallsPtyLoggerForSessionLog(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available")
	}
	if runtime.GOOS == "windows" {
		t.Skip("cross-compiling embedded linux binaries on Windows CI is unsupported")
	}
	dc := &mockDockerClient{available: true, imageUser: "agent"}
	img := runCustomDockerfile(t, dc, func(p *profile.Profile, _ string) {
		p.Kubernetes = &profile.KubernetesConfig{SessionLog: true}
	})

	if len(dc.builds) != 2 {
		t.Fatalf("builds = %d, want 2 (base + overlay)", len(dc.builds))
	}
	overlay := dc.builds[1]
	for _, name := range []string{"pty-logger-amd64", "pty-logger-arm64"} {
		if len(overlay.contextFiles[name]) == 0 {
			t.Errorf("overlay context missing %s", name)
		}
	}
	if !strings.Contains(string(overlay.contextFiles["Dockerfile"]), "/usr/local/bin/pty-logger") {
		t.Error("overlay Dockerfile should install pty-logger")
	}
	if img != overlay.imageName {
		t.Errorf("run image = %q, want overlay image %q", img, overlay.imageName)
	}
}
