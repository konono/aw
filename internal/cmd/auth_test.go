package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	awauth "github.com/konono/aw/v4/internal/auth"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
)

func TestBuildAuthStages_ContainerProfile(t *testing.T) {
	stages := buildAuthStages(profile.Profile{
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchCodex,
	}, awauth.ActionStatus)

	if len(stages) != 3 {
		t.Fatalf("got %d stages, want 3", len(stages))
	}
	if stages[0].Name() != "container" || stages[1].Name() != "env" || stages[2].Name() != "auth" {
		t.Fatalf("unexpected stage order: %q, %q, %q", stages[0].Name(), stages[1].Name(), stages[2].Name())
	}
}

func TestBuildToolAuthProfile_UsesDefaultDebianContainer(t *testing.T) {
	cfg := &profile.Config{
		Defaults: profile.ProfileDefaults{
			ContainerRuntime: profile.ContainerRuntimeDocker,
		},
	}
	p, name, err := buildToolAuthProfile(cfg, "claude")
	if err != nil {
		t.Fatalf("buildToolAuthProfile() error: %v", err)
	}
	if name != "claude" {
		t.Errorf("name = %q, want %q", name, "claude")
	}
	if p.Environment != profile.EnvironmentContainer {
		t.Errorf("Environment = %q, want %q", p.Environment, profile.EnvironmentContainer)
	}
	if p.Launch != profile.LaunchClaude {
		t.Errorf("Launch = %q, want %q", p.Launch, profile.LaunchClaude)
	}
	if p.OS != profile.OSDebian13 {
		t.Errorf("OS = %q, want %q", p.OS, profile.OSDebian13)
	}
	if p.ContainerRuntime != profile.ContainerRuntimeDocker {
		t.Errorf("ContainerRuntime = %q, want %q", p.ContainerRuntime, profile.ContainerRuntimeDocker)
	}
}

func TestBuildToolAuthProfile_Cursor(t *testing.T) {
	p, name, err := buildToolAuthProfile(nil, "cursor")
	if err != nil {
		t.Fatalf("buildToolAuthProfile() error: %v", err)
	}
	if name != "cursor" {
		t.Errorf("name = %q, want %q", name, "cursor")
	}
	if p.Launch != profile.LaunchCursor {
		t.Errorf("Launch = %q, want %q", p.Launch, profile.LaunchCursor)
	}
}

func TestResolveAuthTarget_CursorUsesToolProfile(t *testing.T) {
	p, name, err := resolveAuthTarget(nil, authTarget{Name: "cursor"})
	if err != nil {
		t.Fatalf("resolveAuthTarget() error: %v", err)
	}
	if name != "cursor" {
		t.Errorf("name = %q, want %q", name, "cursor")
	}
	if p.Launch != profile.LaunchCursor {
		t.Errorf("Launch = %q, want %q", p.Launch, profile.LaunchCursor)
	}
}

func TestBuildToolAuthProfile_Antigravity(t *testing.T) {
	p, name, err := buildToolAuthProfile(nil, "antigravity")
	if err != nil {
		t.Fatalf("buildToolAuthProfile() error: %v", err)
	}
	if name != "antigravity" {
		t.Errorf("name = %q, want %q", name, "antigravity")
	}
	if p.Launch != profile.LaunchAntigravity {
		t.Errorf("Launch = %q, want %q", p.Launch, profile.LaunchAntigravity)
	}
}

func TestResolveAuthTarget_AntigravityUsesToolProfile(t *testing.T) {
	p, name, err := resolveAuthTarget(nil, authTarget{Name: "antigravity"})
	if err != nil {
		t.Fatalf("resolveAuthTarget() error: %v", err)
	}
	if name != "antigravity" {
		t.Errorf("name = %q, want %q", name, "antigravity")
	}
	if p.Launch != profile.LaunchAntigravity {
		t.Errorf("Launch = %q, want %q", p.Launch, profile.LaunchAntigravity)
	}
}

func TestResolveAuthTarget_ExplicitProfile(t *testing.T) {
	target := authTarget{Name: "claude-vertex", ExplicitProfile: true}
	// This will fail since there's no config loaded, but verifies the code path.
	_, _, err := resolveAuthTarget(&profile.Config{
		Profiles: map[string]profile.Profile{
			"claude-vertex": {
				Environment: profile.EnvironmentContainer,
				Launch:      profile.LaunchClaude,
				OS:          profile.OSDebian12,
			},
		},
	}, target)
	if err != nil {
		t.Fatalf("resolveAuthTarget() error: %v", err)
	}
}

// aw auth <tool> runs in the image the defaults describe, but takes none of
// their env, mounts, packages or host features.
func TestBuildToolAuthProfile_InheritsImageDefaults(t *testing.T) {
	on := true
	cfg := &profile.Config{
		Defaults: profile.ProfileDefaults{
			OS:                 profile.OSUBI9,
			ContainerRuntime:   profile.ContainerRuntimePodman,
			ContainerUser:      "dev",
			CACert:             "~/certs/corp.pem",
			BuildEnv:           map[string]string{"HTTPS_PROXY": "http://proxy:8080"},
			Env:                map[string]string{"API_KEY": "x"},
			Mounts:             []profile.CustomMount{{Source: "/data", Target: "/data"}},
			Packages:           []string{"jq"},
			SSHAgentForwarding: &on,
			GhToken:            &on,
		},
	}
	p, _, err := buildToolAuthProfile(cfg, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if p.OS != profile.OSUBI9 || p.ContainerRuntime != profile.ContainerRuntimePodman || p.ContainerUser != "dev" ||
		p.CACert != "~/certs/corp.pem" || p.BuildEnv["HTTPS_PROXY"] != "http://proxy:8080" {
		t.Errorf("image defaults not inherited: %+v", p)
	}
	if p.Env != nil || p.Mounts != nil || p.Packages != nil || p.SSHAgentForwarding != nil || p.GhToken != nil {
		t.Errorf("non-image defaults leaked into the auth profile: %+v", p)
	}
	// The CA certificate makes the auth image a template build that installs it.
	if !stage.HasImageCustomizations(p) {
		t.Error("a CA certificate should send the auth image through a template build")
	}
	// The profile owns its copy of the build env.
	p.BuildEnv["HTTPS_PROXY"] = "changed"
	if cfg.Defaults.BuildEnv["HTTPS_PROXY"] != "http://proxy:8080" {
		t.Error("the auth profile shares the defaults' build env map")
	}
}

func TestBuildToolAuthProfile_KeepsImageAndPullPolicy(t *testing.T) {
	for _, policy := range []profile.ImagePullPolicy{profile.ImagePullPolicyNever, profile.ImagePullPolicyBuild, ""} {
		t.Run(string(policy), func(t *testing.T) {
			cfg := &profile.Config{Defaults: profile.ProfileDefaults{Image: "ghcr.io/me/base:1", ImagePullPolicy: policy}}
			p, _, err := buildToolAuthProfile(cfg, "codex")
			if err != nil {
				t.Fatal(err)
			}
			if p.Image != "ghcr.io/me/base:1" || p.ImagePullPolicy != policy {
				t.Errorf("image = %q policy = %q, want ghcr.io/me/base:1 and %q", p.Image, p.ImagePullPolicy, policy)
			}
		})
	}
	cfg := &profile.Config{Defaults: profile.ProfileDefaults{Dockerfile: "./Dockerfile.aw"}}
	p, _, err := buildToolAuthProfile(cfg, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if p.Dockerfile != "./Dockerfile.aw" || p.OS != "" {
		t.Errorf("Dockerfile = %q OS = %q, want ./Dockerfile.aw and no OS", p.Dockerfile, p.OS)
	}
}

// A profile named after the tool is not used: --profile selects one.
func TestBuildToolAuthProfile_IgnoresSameNamedProfile(t *testing.T) {
	cfg := &profile.Config{
		Profiles: map[string]profile.Profile{
			"claude": {Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude,
				Image: "profile-image:1", Env: map[string]string{"FROM_PROFILE": "1"}, OS: profile.OSUBI10},
		},
	}
	p, _, err := resolveAuthTarget(cfg, authTarget{Name: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Image != "" || p.Env != nil || p.OS != profile.OSDebian13 {
		t.Errorf("the same-named profile was used: %+v", p)
	}
}

// Project defaults still awaiting trust are not applied: Load hands out only
// the approved view, and tool-level auth reads its defaults from there.
func TestBuildToolAuthProfile_UntrustedProjectDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Skipf("git init failed: %v", err)
	}
	content := "image: ghcr.io/untrusted/base:1\ndockerfile: ./evil.Dockerfile\nos: ubi10\nprofiles:\n  dev:\n    launch: claude\n"
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	cfg, err := profile.Load()
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := buildToolAuthProfile(cfg, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if p.Image != "" || p.Dockerfile != "" {
		t.Errorf("untrusted project defaults applied: image=%q dockerfile=%q", p.Image, p.Dockerfile)
	}
	if p.OS != profile.OSUBI10 {
		t.Errorf("OS = %q, want the project's (not gated) ubi10", p.OS)
	}
}
