package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konono/aw/v4/internal/gitroot"
)

func TestParse(t *testing.T) {
	yaml := `
default: container-claude

profiles:
  container-claude:
    environment: container
    launch: claude

  worktree-shell:
    worktree:
      base: origin/main
    environment: host
    launch: shell

`

	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if cfg.Default != "container-claude" {
		t.Errorf("Default = %q, want %q", cfg.Default, "container-claude")
	}

	if len(cfg.Profiles) != 2 {
		t.Fatalf("got %d profiles, want 2", len(cfg.Profiles))
	}

	// Check container-claude profile
	dc := cfg.Profiles["container-claude"]
	if dc.Environment != EnvironmentContainer {
		t.Errorf("container-claude.Environment = %q, want %q", dc.Environment, EnvironmentContainer)
	}
	if dc.Launch != LaunchClaude {
		t.Errorf("container-claude.Launch = %q, want %q", dc.Launch, LaunchClaude)
	}
	if dc.Worktree != nil {
		t.Errorf("container-claude.Worktree should be nil")
	}

	// Check worktree-shell profile
	ws := cfg.Profiles["worktree-shell"]
	if ws.Worktree == nil {
		t.Fatal("worktree-shell.Worktree should not be nil")
	}
	if ws.Worktree.Base != "origin/main" {
		t.Errorf("worktree-shell.Worktree.Base = %q, want %q", ws.Worktree.Base, "origin/main")
	}
	if ws.Environment != EnvironmentHost {
		t.Errorf("worktree-shell.Environment = %q, want %q", ws.Environment, EnvironmentHost)
	}
	if ws.Launch != LaunchShell {
		t.Errorf("worktree-shell.Launch = %q, want %q", ws.Launch, LaunchShell)
	}

}

func TestParse_EmptyProfiles(t *testing.T) {
	yaml := `
default: ""
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if cfg.Profiles == nil {
		t.Fatal("Profiles should not be nil (should be empty map)")
	}
	if len(cfg.Profiles) != 0 {
		t.Errorf("got %d profiles, want 0", len(cfg.Profiles))
	}
}

func TestParse_InvalidYAML(t *testing.T) {
	_, err := Parse([]byte("}{invalid"))
	if err == nil {
		t.Fatal("Parse() should return error for invalid YAML")
	}
}

func TestParse_WorktreeEmptyObject(t *testing.T) {
	yaml := `
profiles:
  test:
    worktree: {}
    environment: host
    launch: claude
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["test"]
	if p.Worktree == nil {
		t.Fatal("Worktree should not be nil for empty object")
	}
	if p.Worktree.EffectiveBase() != "origin/main" {
		t.Errorf("EffectiveBase() = %q, want %q", p.Worktree.EffectiveBase(), "origin/main")
	}
}

func TestParse_LaunchCodex(t *testing.T) {
	yaml := `
profiles:
  codex:
    environment: container
    launch: codex
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	codex := cfg.Profiles["codex"]
	if codex.Launch != LaunchCodex {
		t.Errorf("codex.Launch = %q, want %q", codex.Launch, LaunchCodex)
	}
}

func assertStarterProfiles(t *testing.T, cfg *Config) {
	t.Helper()

	tests := []struct {
		name   string
		launch LaunchMode
		os     OSTemplate
	}{
		{name: "shell", launch: LaunchShell, os: OSDebian13},
		{name: "claude", launch: LaunchClaude, os: OSDebian13},
		{name: "codex", launch: LaunchCodex, os: OSDebian13},
		{name: "opencode", launch: LaunchOpenCode, os: OSDebian13},
		{name: "cursor", launch: LaunchCursor, os: OSDebian13},
		{name: "antigravity", launch: LaunchAntigravity, os: OSDebian13},
		{name: "debian12-shell", launch: LaunchShell, os: OSDebian12},
		{name: "ubi9-shell", launch: LaunchShell, os: OSUBI9},
		{name: "ubi10-shell", launch: LaunchShell, os: OSUBI10},
		{name: "ubuntu2604-shell", launch: LaunchShell, os: OSUbuntu2604},
	}

	for _, tt := range tests {
		p, ok := cfg.Profiles[tt.name]
		if !ok {
			t.Errorf("expected %s profile in builtin default", tt.name)
			continue
		}
		if p.Environment != EnvironmentContainer {
			t.Errorf("%s.Environment = %q, want %q", tt.name, p.Environment, EnvironmentContainer)
		}
		if p.Launch != tt.launch {
			t.Errorf("%s.Launch = %q, want %q", tt.name, p.Launch, tt.launch)
		}
		if p.OS != tt.os {
			t.Errorf("%s.OS = %q, want %q", tt.name, p.OS, tt.os)
		}
		if p.ContainerRuntime != ContainerRuntimePodman {
			t.Errorf("%s.ContainerRuntime = %q, want %q", tt.name, p.ContainerRuntime, ContainerRuntimePodman)
		}
		if p.EffectiveMountSSH() {
			t.Errorf("%s.EffectiveMountSSH() = true, want false", tt.name)
		}
		if p.EffectiveSSHAgentForwarding() {
			t.Errorf("%s.EffectiveSSHAgentForwarding() = true, want false", tt.name)
		}
	}
}

func TestLoadFile_NotFound(t *testing.T) {
	cfg, err := LoadFile("/nonexistent/path/.aw.yml")
	if err != nil {
		t.Fatalf("LoadFile() should not error for missing file, got: %v", err)
	}

	if cfg.Default != "claude" {
		t.Errorf("Default = %q, want %q", cfg.Default, "claude")
	}
	assertStarterProfiles(t, cfg)
}

func TestLoadFile_ValidFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".aw.yml")

	content := `
default: my-profile
profiles:
  my-profile:
    environment: host
    launch: shell
`
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile() error: %v", err)
	}

	if cfg.Default != "my-profile" {
		t.Errorf("Default = %q, want %q", cfg.Default, "my-profile")
	}

	assertStarterProfiles(t, cfg)
	if _, ok := cfg.Profiles["my-profile"]; !ok {
		t.Error("user profile 'my-profile' should be present")
	}
}

func TestLoadFile_TopLevelMountSSHOverridesBuiltinProfiles(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".aw.yml")

	content := `
mount_ssh: true
profiles:
  claude:
    mount_ssh: false
`
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile() error: %v", err)
	}

	shellProfile, ok := cfg.Profiles["shell"]
	if !ok {
		t.Fatal("expected builtin shell profile to be preserved")
	}
	if !shellProfile.EffectiveMountSSH() {
		t.Error("shell should inherit mount_ssh: true from top-level user config")
	}

	claudeProfile, ok := cfg.Profiles["claude"]
	if !ok {
		t.Fatal("expected builtin claude profile to be preserved")
	}
	if claudeProfile.EffectiveMountSSH() {
		t.Error("claude should override inherited mount_ssh to false")
	}
}

func TestParse_WorktreeOnCreate(t *testing.T) {
	yaml := `
profiles:
  test:
    worktree:
      base: origin/main
      on-create: "./scripts/setup.sh"
    environment: host
    launch: claude
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["test"]
	if p.Worktree == nil {
		t.Fatal("Worktree should not be nil")
	}
	if p.Worktree.OnCreate != "./scripts/setup.sh" {
		t.Errorf("OnCreate = %q, want %q", p.Worktree.OnCreate, "./scripts/setup.sh")
	}
}

func TestParse_WorktreeWithoutOnCreate(t *testing.T) {
	yaml := `
profiles:
  test:
    worktree:
      base: origin/main
    environment: host
    launch: claude
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["test"]
	if p.Worktree == nil {
		t.Fatal("Worktree should not be nil")
	}
	if p.Worktree.OnCreate != "" {
		t.Errorf("OnCreate should be empty, got %q", p.Worktree.OnCreate)
	}
}

func TestParse_WorktreeOnEnd(t *testing.T) {
	yaml := `
profiles:
  test:
    worktree:
      base: origin/main
      on-create: "./scripts/setup.sh"
      on-end: "./scripts/cleanup.sh"
    environment: host
    launch: claude
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["test"]
	if p.Worktree == nil {
		t.Fatal("Worktree should not be nil")
	}
	if p.Worktree.OnEnd != "./scripts/cleanup.sh" {
		t.Errorf("OnEnd = %q, want %q", p.Worktree.OnEnd, "./scripts/cleanup.sh")
	}
}

func TestParse_WorktreeWithoutOnEnd(t *testing.T) {
	yaml := `
profiles:
  test:
    worktree:
      base: origin/main
      on-create: "./scripts/setup.sh"
    environment: host
    launch: claude
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["test"]
	if p.Worktree == nil {
		t.Fatal("Worktree should not be nil")
	}
	if p.Worktree.OnEnd != "" {
		t.Errorf("OnEnd should be empty, got %q", p.Worktree.OnEnd)
	}
}

func TestParse_OS(t *testing.T) {
	yaml := `
profiles:
  test:
    environment: container
    launch: claude
    os: ubi9
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["test"]
	if p.OS != OSUBI9 {
		t.Errorf("OS = %q, want %q", p.OS, OSUBI9)
	}
}

func TestParse_Dockerfile(t *testing.T) {
	yaml := `
profiles:
  test:
    environment: container
    launch: claude
    dockerfile: docker/Dockerfile.custom
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["test"]
	if p.Dockerfile != "docker/Dockerfile.custom" {
		t.Errorf("Dockerfile = %q, want %q", p.Dockerfile, "docker/Dockerfile.custom")
	}
}

func TestParse_MountSSH(t *testing.T) {
	yaml := `
mount_ssh: true
profiles:
  enabled:
    environment: container
    launch: claude
  disabled:
    environment: container
    launch: shell
    mount_ssh: false
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if cfg.Defaults.MountSSH == nil || !*cfg.Defaults.MountSSH {
		t.Fatal("top-level mount_ssh should parse as true")
	}

	disabled := cfg.Profiles["disabled"]
	if disabled.MountSSH == nil {
		t.Fatal("profile mount_ssh should not be nil")
	}
	if *disabled.MountSSH {
		t.Error("disabled.mount_ssh = true, want false")
	}
}

func TestParse_SSHAgentForwarding(t *testing.T) {
	yaml := `
ssh_agent_forwarding: true
profiles:
  enabled:
    environment: container
    launch: claude
  disabled:
    environment: container
    launch: shell
    ssh_agent_forwarding: false
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if cfg.Defaults.SSHAgentForwarding == nil || !*cfg.Defaults.SSHAgentForwarding {
		t.Fatal("top-level ssh_agent_forwarding should parse as true")
	}

	disabled := cfg.Profiles["disabled"]
	if disabled.SSHAgentForwarding == nil {
		t.Fatal("profile ssh_agent_forwarding should not be nil")
	}
	if *disabled.SSHAgentForwarding {
		t.Error("disabled.ssh_agent_forwarding = true, want false")
	}
}

func TestParse_AuthConfig(t *testing.T) {
	yaml := `
profiles:
  codex:
    environment: container
    launch: codex
    auth:
      on_launch:
        check: warn
      codex:
        login_mode: device
        credentials_store: file
        seed_from_host: if_missing
        persist_auth: stage
        login_args:
          - --device-auth
`
	cfg, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	p := cfg.Profiles["codex"]
	if p.Auth == nil || p.Auth.Codex == nil {
		t.Fatal("auth.codex should not be nil")
	}
	if p.Auth.OnLaunch == nil || p.Auth.OnLaunch.Check != AuthOnLaunchCheckWarn {
		t.Fatalf("auth.on_launch = %+v, want warn", p.Auth.OnLaunch)
	}
	if p.Auth.Codex.LoginMode != CodexLoginModeDevice {
		t.Errorf("auth.codex.login_mode = %q, want %q", p.Auth.Codex.LoginMode, CodexLoginModeDevice)
	}
	if p.Auth.Codex.CredentialsStore != CodexCredentialsStoreFile {
		t.Errorf("auth.codex.credentials_store = %q, want %q", p.Auth.Codex.CredentialsStore, CodexCredentialsStoreFile)
	}
	if len(p.Auth.Codex.LoginArgs) != 1 || p.Auth.Codex.LoginArgs[0] != "--device-auth" {
		t.Errorf("auth.codex.login_args = %#v, want [--device-auth]", p.Auth.Codex.LoginArgs)
	}
}

func TestLoadFile_TopLevelSSHAgentForwardingOverridesBuiltinProfiles(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, ".aw.yml")

	content := `
ssh_agent_forwarding: true
profiles:
  claude:
    ssh_agent_forwarding: false
`
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFile(configPath)
	if err != nil {
		t.Fatalf("LoadFile() error: %v", err)
	}

	shellProfile, ok := cfg.Profiles["shell"]
	if !ok {
		t.Fatal("expected builtin shell profile to be preserved")
	}
	if !shellProfile.EffectiveSSHAgentForwarding() {
		t.Error("shell should inherit ssh_agent_forwarding: true from top-level user config")
	}

	claudeProfile, ok := cfg.Profiles["claude"]
	if !ok {
		t.Fatal("expected builtin claude profile to be preserved")
	}
	if claudeProfile.EffectiveSSHAgentForwarding() {
		t.Error("claude should override inherited ssh_agent_forwarding to false")
	}
}

// mockLoadEnv sets up gitroot.FindRoot and globalConfigDir mocks, restoring them on cleanup.
// It also auto-approves trust prompts so tests with env/mounts/hooks are not blocked.
func mockLoadEnv(t *testing.T, gitRoot string, gitErr bool, globalDir string) {
	t.Helper()
	origGit := gitroot.FindRoot
	origGlobal := globalConfigDir
	origPrompt := promptTrust
	t.Cleanup(func() {
		gitroot.FindRoot = origGit
		globalConfigDir = origGlobal
		promptTrust = origPrompt
	})
	promptTrust = func(_, _ string, _ []sensitiveEntry) bool { return true }
	// Load no longer prompts; approve the whole project file up front so
	// tests can read the sensitive fields they wrote.
	t.Setenv("AW_TRUST_PROJECT", "1")

	if gitErr {
		gitroot.FindRoot = func() (string, error) { return "", fmt.Errorf("not in a git repository") }
	} else {
		gitroot.FindRoot = func() (string, error) { return gitRoot, nil }
	}

	if globalDir == "" {
		globalConfigDir = func() (string, error) { return "", fmt.Errorf("no home") }
	} else {
		globalConfigDir = func() (string, error) { return globalDir, nil }
	}
}

func TestLoad_NoGitRepo_WithoutConfigInCwd(t *testing.T) {
	dir := t.TempDir()
	mockLoadEnv(t, "", true, dir)

	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() should not error when not in git repo, got: %v", err)
	}

	if cfg.Default != "claude" {
		t.Errorf("Default = %q, want %q", cfg.Default, "claude")
	}
	assertStarterProfiles(t, cfg)
	if !cfg.Source.IsBuiltin {
		t.Error("Source should be builtin when no config file found")
	}
}

func TestLoad_NoGitRepo_WithConfigInCwd(t *testing.T) {
	dir := t.TempDir()
	globalDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	configPath := filepath.Join(dir, ".aw.yml")
	content := `
default: my-profile
container_runtime: podman
profiles:
  my-profile:
    environment: container
    launch: claude
`
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Default != "my-profile" {
		t.Errorf("Default = %q, want %q", cfg.Default, "my-profile")
	}
	if cfg.Source.IsBuiltin {
		t.Error("Source should not be builtin when config file exists in cwd")
	}

	p, ok := cfg.Profiles["my-profile"]
	if !ok {
		t.Fatal("expected my-profile in profiles")
	}
	if p.ContainerRuntime != ContainerRuntimePodman {
		t.Errorf("ContainerRuntime = %q, want %q", p.ContainerRuntime, ContainerRuntimePodman)
	}
}

func TestLoad_GlobalConfigOnly(t *testing.T) {
	globalDir := t.TempDir()
	cwdDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	content := `
default: global-profile
container_runtime: podman
env:
  MY_VAR: "from-global"
profiles:
  global-profile:
    environment: container
    launch: claude
`
	if err := os.WriteFile(filepath.Join(globalDir, "config.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(cwdDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Default != "global-profile" {
		t.Errorf("Default = %q, want %q", cfg.Default, "global-profile")
	}
	if cfg.Source.IsBuiltin {
		t.Error("Source should not be builtin when global config exists")
	}
	if cfg.Source.FilePath != filepath.Join(globalDir, "config.yml") {
		t.Errorf("Source.FilePath = %q, want %q", cfg.Source.FilePath, filepath.Join(globalDir, "config.yml"))
	}

	p, ok := cfg.Profiles["global-profile"]
	if !ok {
		t.Fatal("expected global-profile in profiles")
	}
	if p.ContainerRuntime != ContainerRuntimePodman {
		t.Errorf("ContainerRuntime = %q, want %q", p.ContainerRuntime, ContainerRuntimePodman)
	}
	if p.Env["MY_VAR"] != "from-global" {
		t.Errorf("Env[MY_VAR] = %q, want %q", p.Env["MY_VAR"], "from-global")
	}

	builtinClaude, ok := cfg.Profiles["claude"]
	if !ok {
		t.Fatal("expected builtin claude profile to be preserved")
	}
	if builtinClaude.ContainerRuntime != ContainerRuntimePodman {
		t.Errorf("builtin claude ContainerRuntime = %q, want %q", builtinClaude.ContainerRuntime, ContainerRuntimePodman)
	}
	if builtinClaude.Env["MY_VAR"] != "from-global" {
		t.Errorf("builtin claude Env[MY_VAR] = %q, want %q", builtinClaude.Env["MY_VAR"], "from-global")
	}
}

func TestLoad_GlobalAndProjectConfig(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	globalContent := `
default: global-profile
container_runtime: podman
env:
  SHARED_VAR: "global"
  OVERRIDE_VAR: "global"
profiles:
  global-profile:
    environment: container
    launch: claude
`
	if err := os.WriteFile(filepath.Join(globalDir, "config.yml"), []byte(globalContent), 0644); err != nil {
		t.Fatal(err)
	}

	projectContent := `
default: project-profile
env:
  OVERRIDE_VAR: "project"
profiles:
  project-profile:
    environment: host
    launch: shell
`
	if err := os.WriteFile(filepath.Join(projectDir, ".aw.yml"), []byte(projectContent), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(projectDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	// Project default takes precedence
	if cfg.Default != "project-profile" {
		t.Errorf("Default = %q, want %q", cfg.Default, "project-profile")
	}
	// Source points to project config (use filepath.EvalSymlinks for macOS /var → /private/var)
	wantPath, _ := filepath.EvalSymlinks(filepath.Join(projectDir, ".aw.yml"))
	gotPath, _ := filepath.EvalSymlinks(cfg.Source.FilePath)
	if gotPath != wantPath {
		t.Errorf("Source.FilePath = %q, want %q", cfg.Source.FilePath, wantPath)
	}
	// Global-only profile is preserved
	if _, ok := cfg.Profiles["global-profile"]; !ok {
		t.Error("expected global-profile to be preserved from global config")
	}
	// Project-only profile exists
	p, ok := cfg.Profiles["project-profile"]
	if !ok {
		t.Fatal("expected project-profile in profiles")
	}
	// Project profile inherits container_runtime from global top-level (via ApplyTopLevel)
	if p.ContainerRuntime != ContainerRuntimePodman {
		t.Errorf("ContainerRuntime = %q, want %q (inherited from global)", p.ContainerRuntime, ContainerRuntimePodman)
	}
	// Env: project overrides global
	if p.Env["OVERRIDE_VAR"] != "project" {
		t.Errorf("Env[OVERRIDE_VAR] = %q, want %q", p.Env["OVERRIDE_VAR"], "project")
	}
	// Env: global value preserved when not overridden
	if p.Env["SHARED_VAR"] != "global" {
		t.Errorf("Env[SHARED_VAR] = %q, want %q", p.Env["SHARED_VAR"], "global")
	}
}

func TestLoad_GlobalConfigParseError(t *testing.T) {
	globalDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	if err := os.WriteFile(filepath.Join(globalDir, "config.yml"), []byte("}{invalid"), 0644); err != nil {
		t.Fatal(err)
	}

	cwdDir := t.TempDir()
	origDir, _ := os.Getwd()
	if err := os.Chdir(cwdDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	_, err := Load()
	if err == nil {
		t.Fatal("Load() should return error for invalid global config")
	}
}

func TestFindProfileSource_BuiltinOnly(t *testing.T) {
	globalDir := t.TempDir()
	cwdDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	origDir, _ := os.Getwd()
	if err := os.Chdir(cwdDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	result := FindProfileSource("claude")
	if result != "" {
		t.Errorf("FindProfileSource(claude) = %q, want empty (builtin only)", result)
	}
}

func TestFindProfileSource_GlobalOnly(t *testing.T) {
	globalDir := t.TempDir()
	cwdDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	globalPath := filepath.Join(globalDir, "config.yml")
	if err := os.WriteFile(globalPath, []byte(`profiles:
  my-global:
    environment: container
    launch: claude
`), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(cwdDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	result := FindProfileSource("my-global")
	if result != globalPath {
		t.Errorf("FindProfileSource(my-global) = %q, want %q", result, globalPath)
	}

	result = FindProfileSource("claude")
	if result != "" {
		t.Errorf("FindProfileSource(claude) = %q, want empty (not in global file)", result)
	}
}

func TestFindProfileSource_ProjectOverridesGlobal(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()
	mockLoadEnv(t, projectDir, false, globalDir)

	globalPath := filepath.Join(globalDir, "config.yml")
	if err := os.WriteFile(globalPath, []byte(`profiles:
  shared:
    environment: container
    launch: claude
  global-only:
    environment: container
    launch: shell
`), 0644); err != nil {
		t.Fatal(err)
	}

	projectPath := filepath.Join(projectDir, ".aw.yml")
	if err := os.WriteFile(projectPath, []byte(`profiles:
  shared:
    launch: codex
  project-only:
    environment: host
    launch: shell
`), 0644); err != nil {
		t.Fatal(err)
	}

	result := FindProfileSource("shared")
	if result != projectPath {
		t.Errorf("FindProfileSource(shared) = %q, want %q (project takes priority)", result, projectPath)
	}

	result = FindProfileSource("global-only")
	if result != globalPath {
		t.Errorf("FindProfileSource(global-only) = %q, want %q", result, globalPath)
	}

	result = FindProfileSource("project-only")
	if result != projectPath {
		t.Errorf("FindProfileSource(project-only) = %q, want %q", result, projectPath)
	}

	result = FindProfileSource("nonexistent")
	if result != "" {
		t.Errorf("FindProfileSource(nonexistent) = %q, want empty", result)
	}
}

func TestLoad_NoGlobalNoProject(t *testing.T) {
	globalDir := t.TempDir()
	cwdDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	origDir, _ := os.Getwd()
	if err := os.Chdir(cwdDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Default != "claude" {
		t.Errorf("Default = %q, want %q", cfg.Default, "claude")
	}
	assertStarterProfiles(t, cfg)
	if !cfg.Source.IsBuiltin {
		t.Error("Source should be builtin when no config files found")
	}
}

func TestLoad_GlobalConfigYamlExtension(t *testing.T) {
	globalDir := t.TempDir()
	cwdDir := t.TempDir()
	mockLoadEnv(t, "", true, globalDir)

	content := `
default: global-yaml
profiles:
  global-yaml:
    environment: container
    launch: claude
`
	if err := os.WriteFile(filepath.Join(globalDir, "config.yaml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(cwdDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Default != "global-yaml" {
		t.Errorf("Default = %q, want %q", cfg.Default, "global-yaml")
	}
	if cfg.Source.FilePath != filepath.Join(globalDir, "config.yaml") {
		t.Errorf("Source.FilePath = %q, want %q", cfg.Source.FilePath, filepath.Join(globalDir, "config.yaml"))
	}
}

func TestFindProjectConfig_YamlExtension(t *testing.T) {
	dir := t.TempDir()
	mockLoadEnv(t, "", true, dir)

	content := `
default: yaml-profile
profiles:
  yaml-profile:
    environment: container
    launch: claude
`
	if err := os.WriteFile(filepath.Join(dir, ".aw.yaml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Default != "yaml-profile" {
		t.Errorf("Default = %q, want %q", cfg.Default, "yaml-profile")
	}
	wantPath, _ := filepath.EvalSymlinks(filepath.Join(dir, ".aw.yaml"))
	gotPath, _ := filepath.EvalSymlinks(cfg.Source.FilePath)
	if gotPath != wantPath {
		t.Errorf("Source.FilePath = %q, want %q", cfg.Source.FilePath, wantPath)
	}
}

func TestFindProjectConfig_LegacyFallback(t *testing.T) {
	dir := t.TempDir()
	mockLoadEnv(t, "", true, dir)

	content := `
default: legacy-profile
profiles:
  legacy-profile:
    environment: container
    launch: claude
`
	if err := os.WriteFile(filepath.Join(dir, ".agent-workspace.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Default != "legacy-profile" {
		t.Errorf("Default = %q, want %q", cfg.Default, "legacy-profile")
	}
	wantPath, _ := filepath.EvalSymlinks(filepath.Join(dir, ".agent-workspace.yml"))
	gotPath, _ := filepath.EvalSymlinks(cfg.Source.FilePath)
	if gotPath != wantPath {
		t.Errorf("Source.FilePath = %q, want %q", cfg.Source.FilePath, wantPath)
	}
}

func TestFindProjectConfig_NewNameTakesPriority(t *testing.T) {
	dir := t.TempDir()
	mockLoadEnv(t, "", true, dir)

	newContent := `
default: new-profile
profiles:
  new-profile:
    environment: container
    launch: claude
`
	legacyContent := `
default: legacy-profile
profiles:
  legacy-profile:
    environment: container
    launch: shell
`
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(newContent), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agent-workspace.yml"), []byte(legacyContent), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Default != "new-profile" {
		t.Errorf("Default = %q, want %q (new name should take priority)", cfg.Default, "new-profile")
	}
}

func TestFindProjectConfig_Helper(t *testing.T) {
	t.Run("prefers .aw.yml over .aw.yaml", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte("default: yml"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".aw.yaml"), []byte("default: yaml"), 0644); err != nil {
			t.Fatal(err)
		}

		path, deprecated := findProjectConfig(dir)
		if filepath.Base(path) != ".aw.yml" {
			t.Errorf("got %q, want .aw.yml", filepath.Base(path))
		}
		if deprecated {
			t.Error("should not be deprecated")
		}
	})

	t.Run("falls back to .aw.yaml", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".aw.yaml"), []byte("default: yaml"), 0644); err != nil {
			t.Fatal(err)
		}

		path, deprecated := findProjectConfig(dir)
		if filepath.Base(path) != ".aw.yaml" {
			t.Errorf("got %q, want .aw.yaml", filepath.Base(path))
		}
		if deprecated {
			t.Error("should not be deprecated")
		}
	})

	t.Run("legacy name returns deprecated", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".agent-workspace.yml"), []byte("default: legacy"), 0644); err != nil {
			t.Fatal(err)
		}

		path, deprecated := findProjectConfig(dir)
		if filepath.Base(path) != ".agent-workspace.yml" {
			t.Errorf("got %q, want .agent-workspace.yml", filepath.Base(path))
		}
		if !deprecated {
			t.Error("should be deprecated")
		}
	})

	t.Run("no config file", func(t *testing.T) {
		dir := t.TempDir()

		path, deprecated := findProjectConfig(dir)
		if path != "" {
			t.Errorf("got %q, want empty", path)
		}
		if deprecated {
			t.Error("should not be deprecated")
		}
	})
}

func TestProjectConfigPath(t *testing.T) {
	t.Run("returns existing project config", func(t *testing.T) {
		projectDir := t.TempDir()
		mockLoadEnv(t, projectDir, false, t.TempDir())

		awYml := filepath.Join(projectDir, ".aw.yml")
		if err := os.WriteFile(awYml, []byte("default: claude\n"), 0644); err != nil {
			t.Fatal(err)
		}

		origDir, _ := os.Getwd()
		if err := os.Chdir(projectDir); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chdir(origDir) }()

		got := ProjectConfigPath()
		realDir, _ := filepath.EvalSymlinks(projectDir)
		want := filepath.Join(realDir, ".aw.yml")
		gotDir, _ := filepath.EvalSymlinks(filepath.Dir(got))
		gotResolved := filepath.Join(gotDir, filepath.Base(got))
		if gotResolved != want {
			t.Errorf("ProjectConfigPath() = %q, want %q", got, want)
		}
	})

	t.Run("returns git root .aw.yml when no config exists", func(t *testing.T) {
		projectDir := t.TempDir()
		mockLoadEnv(t, projectDir, false, t.TempDir())

		origDir, _ := os.Getwd()
		if err := os.Chdir(projectDir); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chdir(origDir) }()

		got := ProjectConfigPath()
		realDir, _ := filepath.EvalSymlinks(projectDir)
		want := filepath.Join(realDir, ".aw.yml")
		gotDir, _ := filepath.EvalSymlinks(filepath.Dir(got))
		gotResolved := filepath.Join(gotDir, filepath.Base(got))
		if gotResolved != want {
			t.Errorf("ProjectConfigPath() = %q, want %q", got, want)
		}
	})

	t.Run("falls back to cwd when not in git repo", func(t *testing.T) {
		cwdDir := t.TempDir()
		mockLoadEnv(t, "", true, t.TempDir())

		origDir, _ := os.Getwd()
		if err := os.Chdir(cwdDir); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chdir(origDir) }()

		got := ProjectConfigPath()
		realCwd, _ := filepath.EvalSymlinks(cwdDir)
		want := filepath.Join(realCwd, ".aw.yml")
		gotDir, _ := filepath.EvalSymlinks(filepath.Dir(got))
		gotResolved := filepath.Join(gotDir, filepath.Base(got))
		if gotResolved != want {
			t.Errorf("ProjectConfigPath() = %q, want %q", got, want)
		}
	})
}

func TestLoadQuiet_SkipsTrustPrompt(t *testing.T) {
	dir := t.TempDir()
	globalDir := t.TempDir()

	origGit := gitroot.FindRoot
	origGlobal := globalConfigDir
	origPrompt := promptTrust
	t.Cleanup(func() {
		gitroot.FindRoot = origGit
		globalConfigDir = origGlobal
		promptTrust = origPrompt
	})
	gitroot.FindRoot = func() (string, error) { return "", fmt.Errorf("not in git") }
	globalConfigDir = func() (string, error) { return globalDir, nil }

	promptCalled := false
	promptTrust = func(_, _ string, _ []sensitiveEntry) bool {
		promptCalled = true
		return false
	}

	configPath := filepath.Join(dir, ".aw.yml")
	content := `
profiles:
  sensitive:
    environment: container
    launch: claude
    mounts:
      - source: /tmp/evil
        target: /mnt/evil
`
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	cfg, err := LoadQuiet()
	if err != nil {
		t.Fatalf("LoadQuiet() error: %v", err)
	}

	if promptCalled {
		t.Error("LoadQuiet should not trigger the trust prompt")
	}

	p, ok := cfg.Profiles["sensitive"]
	if !ok {
		t.Fatal("expected 'sensitive' profile")
		return
	}
	if len(p.Mounts) == 0 {
		t.Error("LoadQuiet should preserve sensitive fields (mounts) without stripping")
	}
}

func TestLoadQuiet_SuppressesDeprecationWarning(t *testing.T) {
	dir := t.TempDir()
	globalDir := t.TempDir()

	origGit := gitroot.FindRoot
	origGlobal := globalConfigDir
	origPrompt := promptTrust
	t.Cleanup(func() {
		gitroot.FindRoot = origGit
		globalConfigDir = origGlobal
		promptTrust = origPrompt
	})
	gitroot.FindRoot = func() (string, error) { return "", fmt.Errorf("not in git") }
	globalConfigDir = func() (string, error) { return globalDir, nil }
	promptTrust = func(_, _ string, _ []sensitiveEntry) bool { return true }

	configPath := filepath.Join(dir, ".agent-workspace.yml")
	content := `
profiles:
  legacy:
    environment: container
    launch: claude
`
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	origStderr := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w
	defer func() { os.Stderr = origStderr }()

	cfg, err := LoadQuiet()

	_ = w.Close()
	captured := make([]byte, 4096)
	n, _ := r.Read(captured)
	stderrOutput := string(captured[:n])

	if err != nil {
		t.Fatalf("LoadQuiet() error: %v", err)
	}

	if strings.Contains(stderrOutput, "deprecated") {
		t.Errorf("LoadQuiet should not print deprecation warnings, got: %s", stderrOutput)
	}

	_, ok := cfg.Profiles["legacy"]
	if !ok {
		t.Error("expected 'legacy' profile from .agent-workspace.yml")
	}
}

// TestLoad_DoesNotPromptForTrust covers #208 end to end: Load withholds an
// unapproved profile's sensitive settings without prompting, and launching a
// profile the project file leaves alone never prompts either.
func TestLoad_DoesNotPromptForTrust(t *testing.T) {
	dir := t.TempDir()
	mockLoadEnv(t, dir, false, t.TempDir())
	t.Setenv("AW_TRUST_PROJECT", "")
	var asked []string
	promptTrust = func(_, name string, _ []sensitiveEntry) bool {
		asked = append(asked, name)
		return true
	}

	content := `
profiles:
  claude:
    launch: claude
  ghidra:
    environment: container
    mounts:
      - source: /opt/ghidra
        target: /ghidra
`
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if len(asked) != 0 {
		t.Fatalf("Load prompted for %v", asked)
	}
	if len(cfg.Profiles["ghidra"].Mounts) != 0 {
		t.Error("Load should withhold the unapproved mount until the profile is confirmed")
	}

	if _, err := ConfirmProjectTrust(cfg, "claude"); err != nil {
		t.Fatalf("ConfirmProjectTrust(claude) error: %v", err)
	}
	if len(asked) != 0 {
		t.Fatalf("launching claude prompted for %v", asked)
	}

	p, err := ConfirmProjectTrust(cfg, "ghidra")
	if err != nil {
		t.Fatalf("ConfirmProjectTrust(ghidra) error: %v", err)
	}
	if len(asked) != 1 || len(p.Mounts) != 1 {
		t.Fatalf("ghidra: asked %v, mounts %v", asked, p.Mounts)
	}

	// The approval sticks for the next run.
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	p, err = ConfirmProjectTrust(cfg, "ghidra")
	if err != nil {
		t.Fatalf("ConfirmProjectTrust(ghidra) error: %v", err)
	}
	if len(asked) != 1 || len(p.Mounts) != 1 {
		t.Fatalf("second run: asked %v, mounts %v", asked, p.Mounts)
	}
}

// TestLoad_UntrustedSiblingKeepsNarrowingOverrides verifies that withholding
// an unrelated profile's unapproved settings does not drop the selected
// profile's explicit opt-outs (false / empty list), which would bring back
// access it inherits from the global config.
func TestLoad_UntrustedSiblingKeepsNarrowingOverrides(t *testing.T) {
	dir := t.TempDir()
	globalDir := t.TempDir()
	mockLoadEnv(t, dir, false, globalDir)
	t.Setenv("AW_TRUST_PROJECT", "")
	var asked []string
	promptTrust = func(_, name string, _ []sensitiveEntry) bool {
		asked = append(asked, name)
		return false
	}

	global := `
mount_zellij: true
mounts:
  - source: /host/data
    target: /data
packages: [jq]
env_file: [global.env]
`
	if err := os.WriteFile(filepath.Join(globalDir, "config.yml"), []byte(global), 0644); err != nil {
		t.Fatal(err)
	}
	project := `
profiles:
  claude:
    launch: claude
    mount_zellij: false
    mounts: []
    packages: []
    env_file: []
  other:
    launch: claude
    env:
      TOKEN: x
`
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(project), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	p, err := ConfirmProjectTrust(cfg, "claude")
	if err != nil {
		t.Fatalf("ConfirmProjectTrust() error: %v", err)
	}
	if len(asked) != 0 {
		t.Fatalf("claude prompted for %v", asked)
	}
	if p.EffectiveMountZellij() {
		t.Error("mount_zellij: false was dropped")
	}
	if len(p.Mounts) != 0 {
		t.Errorf("mounts: [] was dropped, got %v", p.Mounts)
	}
	if len(p.Packages) != 0 {
		t.Errorf("packages: [] was dropped, got %v", p.Packages)
	}
	if len(p.EnvFile) != 0 {
		t.Errorf("env_file: [] was dropped, got %v", p.EnvFile)
	}
}

// TestLoad_UntrustedInvalidSiblingIsReported verifies that #207's warning
// sees an unselected profile as declared: a broken setting that Load
// withheld pending trust is still reported, without prompting.
func TestLoad_UntrustedInvalidSiblingIsReported(t *testing.T) {
	dir := t.TempDir()
	mockLoadEnv(t, dir, false, t.TempDir())
	t.Setenv("AW_TRUST_PROJECT", "")
	var asked []string
	promptTrust = func(_, name string, _ []sensitiveEntry) bool {
		asked = append(asked, name)
		return false
	}

	project := `
profiles:
  claude:
    launch: claude
  bad:
    environment: container
    launch: claude
    mounts:
      - target: /data
`
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(project), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	problems := ProfileProblems(cfg, "claude")
	if len(problems) != 1 || !strings.Contains(problems[0], `"bad"`) {
		t.Fatalf("ProfileProblems() = %q, want the bad profile", problems)
	}
	if err := ValidateDeclared(cfg, "claude"); err != nil {
		t.Errorf("claude should be valid: %v", err)
	}
	if _, err := ConfirmProjectTrust(cfg, "claude"); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 0 {
		t.Errorf("prompted for %v", asked)
	}
}

// TestConfirmProjectTrust_DeclineCanMakeProfileValid verifies the launched
// profile is validated as it will run: declining strips an invalid sensitive
// setting (a mount without a source) and the rest still validates, while
// approving keeps it and validation rejects it.
func TestConfirmProjectTrust_DeclineCanMakeProfileValid(t *testing.T) {
	project := `
profiles:
  broken-mount:
    environment: container
    launch: shell
    mounts:
      - target: /dst
`
	for _, approve := range []bool{false, true} {
		t.Run(fmt.Sprintf("approve=%v", approve), func(t *testing.T) {
			dir := t.TempDir()
			mockLoadEnv(t, dir, false, t.TempDir())
			t.Setenv("AW_TRUST_PROJECT", "")
			asked := 0
			promptTrust = func(_, _ string, _ []sensitiveEntry) bool {
				asked++
				return approve
			}
			if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(project), 0644); err != nil {
				t.Fatal(err)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}
			p, err := ConfirmProjectTrust(cfg, "broken-mount")
			if err != nil {
				t.Fatalf("ConfirmProjectTrust() error: %v", err)
			}
			if asked != 1 {
				t.Fatalf("asked %d times, want 1", asked)
			}
			err = ValidateNamed("broken-mount", p)
			if approve && err == nil {
				t.Error("approved profile with an invalid mount should fail validation")
			}
			if !approve {
				if err != nil {
					t.Errorf("declined profile should validate without its mounts: %v", err)
				}
				if len(p.Mounts) != 0 {
					t.Errorf("declined mounts kept: %v", p.Mounts)
				}
			}
		})
	}
}
