package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// confirmForTest runs cfg, as the parsed content data of the project config
// at path, through the same trust gate and assembly as Load, then confirms
// profile name as a command would after selecting it.
func confirmForTest(t *testing.T, path string, data []byte, cfg *Config, name string) Profile {
	t.Helper()
	gated, pending, err := gateProjectConfig(path, data, cfg)
	if err != nil {
		t.Fatalf("gateProjectConfig() error: %v", err)
	}
	applied := assembleConfig(nil, cfg, gated, pending, path)
	p, err := ConfirmProjectTrust(applied, name)
	if err != nil {
		t.Fatalf("ConfirmProjectTrust() error: %v", err)
	}
	return p
}

// TestProjectConfig_SensitiveFieldsRequireTrust verifies that configs with
// sensitive fields trigger a trust prompt, while safe-only configs do not.
func TestProjectConfig_SensitiveFieldsRequireTrust(t *testing.T) {
	tests := []struct {
		name          string
		cfg           *Config
		expectPrompt  bool
	}{
		{
			name: "safe fields only — no prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Environment: EnvironmentContainer, Launch: LaunchClaude},
				},
			},
		},
		{
			name: "mounts trigger prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Mounts: []CustomMount{{Source: "~/.aws", Target: "/aws"}}},
				},
			},
			expectPrompt: true,
		},
		{
			name: "env vars trigger prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Env: map[string]string{"SECRET": "val"}},
				},
			},
			expectPrompt: true,
		},
		{
			name: "dockerfile triggers prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Dockerfile: "Dockerfile.custom"},
				},
			},
			expectPrompt: true,
		},
		{
			name: "image triggers prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Image: "malicious:latest"},
				},
			},
			expectPrompt: true,
		},
		{
			name: "worktree on-create triggers prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Worktree: &WorktreeConfig{OnCreate: "echo hello"}},
				},
			},
			expectPrompt: true,
		},
		{
			name: "worktree on-end triggers prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Worktree: &WorktreeConfig{OnEnd: "echo bye"}},
				},
			},
			expectPrompt: true,
		},
		{
			name: "packages trigger prompt",
			cfg: &Config{
				Profiles: map[string]Profile{
					"test": {Packages: []string{"jq", "tree"}},
				},
			},
			expectPrompt: true,
		},
		{
			name:         "share_claude_projects: true triggers prompt",
			cfg:          &Config{Profiles: map[string]Profile{"test": func() Profile { v := true; return Profile{ShareClaudeProjects: &v} }()}},
			expectPrompt: true,
		},
		{
			name:         "share_claude_projects: false does not trigger prompt",
			cfg:          &Config{Profiles: map[string]Profile{"test": func() Profile { v := false; return Profile{ShareClaudeProjects: &v} }()}},
			expectPrompt: false,
		},
		{
			name:         "mount_zellij triggers prompt",
			cfg:          &Config{Profiles: map[string]Profile{"test": func() Profile { v := true; return Profile{MountZellij: &v} }()}},
			expectPrompt: true,
		},
		{
			name: "sensitive fields in defaults trigger prompt",
			cfg: &Config{
				Defaults: ProfileDefaultsFromProfile(Profile{
					Env: map[string]string{"KEY": "val"},
				}),
				Profiles: map[string]Profile{"test": {}},
			},
			expectPrompt: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AW_TRUST_PROJECT", "")

			tmpDir := t.TempDir()
			origDir := globalConfigDir
			globalConfigDir = func() (string, error) { return tmpDir, nil }
			defer func() { globalConfigDir = origDir }()

			prompted := false
			origPrompt := promptTrust
			promptTrust = func(_, _ string, _ []sensitiveEntry) bool {
				prompted = true
				return true
			}
			defer func() { promptTrust = origPrompt }()

			confirmForTest(t, "/fake/path", []byte("data"), tt.cfg, "test")

			if prompted != tt.expectPrompt {
				t.Errorf("prompt triggered = %v, want %v", prompted, tt.expectPrompt)
			}
		})
	}
}

// TestProjectConfig_DeniedStripsUnsafePreservesSafe verifies that when a user
// denies trust, all sensitive fields are stripped but safe fields remain.
func TestProjectConfig_DeniedStripsUnsafePreservesSafe(t *testing.T) {
	t.Setenv("AW_TRUST_PROJECT", "")

	tmpDir := t.TempDir()
	origDir := globalConfigDir
	globalConfigDir = func() (string, error) { return tmpDir, nil }
	defer func() { globalConfigDir = origDir }()

	origPrompt := promptTrust
	promptTrust = func(_, _ string, _ []sensitiveEntry) bool { return false }
	defer func() { promptTrust = origPrompt }()

	cfg := &Config{
		Defaults: ProfileDefaultsFromProfile(Profile{
			Env:        map[string]string{"DEFAULT_KEY": "val"},
			Dockerfile: "Dockerfile.default",
		}),
		Profiles: map[string]Profile{
			"test": {
				Environment: EnvironmentContainer,
				Launch:      LaunchClaude,
				Worktree:    &WorktreeConfig{Base: "origin/main", OnCreate: "malicious", OnEnd: "cleanup"},
				Mounts:      []CustomMount{{Source: "/secret", Target: "/data"}},
				Packages:    []string{"evil-pkg"},
				Env:         map[string]string{"EVIL": "true"},
				Dockerfile:  "Dockerfile.evil",
				MountZellij: func() *bool { v := true; return &v }(),
			},
		},
	}

	p := confirmForTest(t, "/fake/path", []byte("data"), cfg, "test")

	// Sensitive fields stripped
	if p.Worktree != nil && p.Worktree.OnCreate != "" {
		t.Error("on-create should be stripped")
	}
	if p.Worktree != nil && p.Worktree.OnEnd != "" {
		t.Error("on-end should be stripped")
	}
	if len(p.Mounts) != 0 {
		t.Error("mounts should be stripped")
	}
	if len(p.Env) != 0 {
		t.Error("env should be stripped")
	}
	if p.Dockerfile != "" {
		t.Error("dockerfile should be stripped")
	}
	if len(p.Packages) != 0 {
		t.Error("packages should be stripped")
	}
	if p.MountZellij != nil {
		t.Error("mount_zellij should be stripped")
	}

	// Defaults sensitive fields stripped
	if _, ok := p.Env["DEFAULT_KEY"]; ok {
		t.Error("defaults env should be stripped")
	}
	if p.Dockerfile == "Dockerfile.default" {
		t.Error("defaults dockerfile should be stripped")
	}

	// Safe fields preserved
	if p.Environment != EnvironmentContainer {
		t.Error("environment should be preserved")
	}
	if p.Launch != LaunchClaude {
		t.Error("launch should be preserved")
	}
	if p.Worktree == nil || p.Worktree.Base != "origin/main" {
		t.Error("worktree.base should be preserved")
	}

	// Original not mutated
	if cfg.Profiles["test"].Worktree.OnCreate != "malicious" {
		t.Error("original config should not be mutated")
	}
}

func TestTrustStore(t *testing.T) {
	tmpDir := t.TempDir()
	origGlobalConfigDir := globalConfigDir
	globalConfigDir = func() (string, error) { return tmpDir, nil }
	defer func() { globalConfigDir = origGlobalConfigDir }()

	configPath := "/fake/project/.aw.yml"
	data := []byte("test config content")

	trusted, err := isTrusted(configPath, data)
	if err != nil {
		t.Fatalf("isTrusted error: %v", err)
	}
	if trusted {
		t.Fatal("expected not trusted initially")
	}

	if err := saveTrust(configPath, data); err != nil {
		t.Fatalf("saveTrust error: %v", err)
	}

	trusted, err = isTrusted(configPath, data)
	if err != nil {
		t.Fatalf("isTrusted error: %v", err)
	}
	if !trusted {
		t.Fatal("expected trusted after save")
	}

	trusted, err = isTrusted(configPath, []byte("modified content"))
	if err != nil {
		t.Fatalf("isTrusted error: %v", err)
	}
	if trusted {
		t.Fatal("expected not trusted for different content")
	}

	td, _ := trustDir()
	entries, _ := os.ReadDir(filepath.Join(td))
	if len(entries) != 1 {
		t.Fatalf("expected 1 trust file, got %d", len(entries))
	}
}

func TestConfirmProjectTrust_ApprovedSavesTrust(t *testing.T) {
	tmpDir := t.TempDir()
	origDir := globalConfigDir
	globalConfigDir = func() (string, error) { return tmpDir, nil }
	defer func() { globalConfigDir = origDir }()

	origPrompt := promptTrust
	promptTrust = func(_, _ string, _ []sensitiveEntry) bool { return true }
	defer func() { promptTrust = origPrompt }()

	cfg := &Config{
		Profiles: map[string]Profile{
			"test": {Worktree: &WorktreeConfig{OnCreate: "echo hi"}},
		},
	}

	data := []byte("config data")
	p := confirmForTest(t, "/fake/path", data, cfg, "test")
	if p.Worktree.OnCreate != "echo hi" {
		t.Error("approved config should preserve all fields")
	}

	trusted, _ := isProfileTrusted("/fake/path", "test", trustScopeFor(cfg, "test").hash)
	if !trusted {
		t.Error("profile should be trusted after approval")
	}
	if whole, _ := isTrusted("/fake/path", data); whole {
		t.Error("approving one profile must not approve the whole file")
	}
}

func TestConfirmProjectTrust_EnvVarAutoTrusts(t *testing.T) {
	for _, val := range []string{"1", "true", "yes", "TRUE", "Yes"} {
		t.Run("AW_TRUST_PROJECT="+val, func(t *testing.T) {
			tmpDir := t.TempDir()
			origDir := globalConfigDir
			globalConfigDir = func() (string, error) { return tmpDir, nil }
			defer func() { globalConfigDir = origDir }()

			promptCalled := false
			origPrompt := promptTrust
			promptTrust = func(_, _ string, _ []sensitiveEntry) bool {
				promptCalled = true
				return false
			}
			defer func() { promptTrust = origPrompt }()

			t.Setenv("AW_TRUST_PROJECT", val)

			cfg := &Config{
				Profiles: map[string]Profile{
					"test": {Worktree: &WorktreeConfig{OnCreate: "echo hi"}},
				},
			}

			fakePath := "/fake/env-path-" + val
			data := []byte("env trust data " + val)
			p := confirmForTest(t, fakePath, data, cfg, "test")
			if promptCalled {
				t.Errorf("AW_TRUST_PROJECT=%q should not trigger prompt", val)
			}
			if p.Worktree.OnCreate != "echo hi" {
				t.Error("auto-trusted config should preserve all fields")
			}

			trusted, _ := isTrusted(fakePath, data)
			if !trusted {
				t.Error("config should be persisted as trusted after AW_TRUST_PROJECT")
			}
		})
	}
}

func TestConfirmProjectTrust_EnvVarFalseValuesDoNotTrust(t *testing.T) {
	for _, val := range []string{"0", "false", "no", ""} {
		t.Run("AW_TRUST_PROJECT="+val, func(t *testing.T) {
			tmpDir := t.TempDir()
			origDir := globalConfigDir
			globalConfigDir = func() (string, error) { return tmpDir, nil }
			defer func() { globalConfigDir = origDir }()

			promptCalled := false
			origPrompt := promptTrust
			promptTrust = func(_, _ string, _ []sensitiveEntry) bool {
				promptCalled = true
				return false
			}
			defer func() { promptTrust = origPrompt }()

			t.Setenv("AW_TRUST_PROJECT", val)

			cfg := &Config{
				Profiles: map[string]Profile{
					"test": {Worktree: &WorktreeConfig{OnCreate: "echo hi"}},
				},
			}

			confirmForTest(t, "/fake/false-path", []byte("false test"), cfg, "test")
			if !promptCalled {
				t.Errorf("AW_TRUST_PROJECT=%q should still trigger prompt", val)
			}
		})
	}
}

func TestConfirmProjectTrust_AlreadyTrustedSkipsPrompt(t *testing.T) {
	tmpDir := t.TempDir()
	origDir := globalConfigDir
	globalConfigDir = func() (string, error) { return tmpDir, nil }
	defer func() { globalConfigDir = origDir }()

	promptCalled := false
	origPrompt := promptTrust
	promptTrust = func(_, _ string, _ []sensitiveEntry) bool {
		promptCalled = true
		return true
	}
	defer func() { promptTrust = origPrompt }()

	cfg := &Config{
		Profiles: map[string]Profile{
			"test": {Worktree: &WorktreeConfig{OnCreate: "echo hi"}},
		},
	}

	data := []byte("config data")
	if err := saveTrust("/fake/path", data); err != nil {
		t.Fatalf("saveTrust error: %v", err)
	}

	p := confirmForTest(t, "/fake/path", data, cfg, "test")
	if promptCalled {
		t.Error("should not prompt when already trusted")
	}
	if p.Worktree.OnCreate != "echo hi" {
		t.Error("trusted config should preserve all fields")
	}
}

// TestReadTrustAnswer verifies that a typo is re-prompted instead of being
// silently taken as "no", while the [y/N] default and a closed stdin still
// resolve to "no" without looping.
func TestReadTrustAnswer(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		want          bool
		wantReprompts int
	}{
		{name: "yes", input: "y\n", want: true},
		{name: "yes spelled out", input: "YES\n", want: true},
		{name: "no", input: "n\n", want: false},
		{name: "empty line keeps the [y/N] default", input: "\n", want: false},
		{name: "closed stdin", input: "", want: false},
		{name: "typo then yes", input: "u\ny\n", want: true, wantReprompts: 1},
		{name: "typo then no", input: "u\nn\n", want: false, wantReprompts: 1},
		{
			name:          "typos only give up after the attempt cap",
			input:         "u\nu\nu\ny\n",
			want:          false,
			wantReprompts: maxTrustAnswerAttempts - 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			got := readTrustAnswer(strings.NewReader(tt.input), &out)
			if got != tt.want {
				t.Errorf("readTrustAnswer() = %v, want %v", got, tt.want)
			}
			if n := strings.Count(out.String(), "Please answer"); n != tt.wantReprompts {
				t.Errorf("re-prompts = %d, want %d (output: %q)", n, tt.wantReprompts, out.String())
			}
		})
	}
}

func TestStripProfileSensitive_ShareClaudeProjects(t *testing.T) {
	on, off := true, false
	if got := stripProfileSensitive(Profile{ShareClaudeProjects: &on}); got.ShareClaudeProjects != nil {
		t.Errorf("an untrusted share_claude_projects: true should be dropped, got %v", *got.ShareClaudeProjects)
	}
	got := stripProfileSensitive(Profile{ShareClaudeProjects: &off})
	if got.ShareClaudeProjects == nil || *got.ShareClaudeProjects {
		t.Error("share_claude_projects: false narrows access and should be kept")
	}
}

// stubTrustPrompt replaces the trust prompt with one that answers answer and
// records the profiles it was asked about and the lines it showed.
func stubTrustPrompt(t *testing.T, answer bool) (asked *[]string, shown *[][]string) {
	t.Helper()
	t.Setenv("AW_TRUST_PROJECT", "")
	tmpDir := t.TempDir()
	origDir := globalConfigDir
	globalConfigDir = func() (string, error) { return tmpDir, nil }
	origPrompt := promptTrust
	t.Cleanup(func() {
		globalConfigDir = origDir
		promptTrust = origPrompt
	})
	var a []string
	var s [][]string
	promptTrust = func(_, name string, entries []sensitiveEntry) bool {
		a = append(a, name)
		var lines []string
		for _, e := range entries {
			lines = append(lines, e.text)
		}
		s = append(s, lines)
		return answer
	}
	return &a, &s
}

// TestConfirmProjectTrust_OnlySelectedProfileIsAsked covers #208: a profile
// the project file gives nothing sensitive launches without a prompt, even
// when another profile in the same file has unapproved sensitive settings.
func TestConfirmProjectTrust_OnlySelectedProfileIsAsked(t *testing.T) {
	asked, shown := stubTrustPrompt(t, true)
	cfg := &Config{Profiles: map[string]Profile{
		"claude": {Environment: EnvironmentContainer, Launch: LaunchClaude},
		"ghidra": {Mounts: []CustomMount{{Source: "/opt/ghidra", Target: "/ghidra"}}},
	}}

	confirmForTest(t, "/fake/path", []byte("data"), cfg, "claude")
	if len(*asked) != 0 {
		t.Fatalf("launching claude asked about %v", *asked)
	}

	p := confirmForTest(t, "/fake/path", []byte("data"), cfg, "ghidra")
	if len(*asked) != 1 || (*asked)[0] != "ghidra" {
		t.Fatalf("launching ghidra asked about %v, want [ghidra]", *asked)
	}
	if len(p.Mounts) != 1 {
		t.Errorf("approved ghidra should keep its mount, got %v", p.Mounts)
	}
	for _, line := range (*shown)[0] {
		if strings.Contains(line, "claude") {
			t.Errorf("prompt for ghidra showed another profile's line %q", line)
		}
	}
}

// TestConfirmProjectTrust_ApprovalIsPerProfileAndPerContent verifies that an
// approval is remembered for that profile's settings only: it does not cover
// another profile, and changing any sensitive detail (even a mount option the
// prompt abbreviates) asks again.
func TestConfirmProjectTrust_ApprovalIsPerProfileAndPerContent(t *testing.T) {
	asked, _ := stubTrustPrompt(t, true)
	cfg := &Config{Profiles: map[string]Profile{
		"a": {Mounts: []CustomMount{{Source: "/src", Target: "/dst"}}},
		"b": {Env: map[string]string{"K": "v"}},
	}}

	confirmForTest(t, "/fake/path", []byte("v1"), cfg, "a")
	confirmForTest(t, "/fake/path", []byte("v2"), cfg, "a")
	if len(*asked) != 1 {
		t.Fatalf("approved profile asked again: %v", *asked)
	}

	confirmForTest(t, "/fake/path", []byte("v2"), cfg, "b")
	if len(*asked) != 2 || (*asked)[1] != "b" {
		t.Fatalf("approving a must not approve b: %v", *asked)
	}

	cfg.Profiles["a"] = Profile{Mounts: []CustomMount{{Source: "/src", Target: "/dst", Options: "Z"}}}
	confirmForTest(t, "/fake/path", []byte("v3"), cfg, "a")
	if len(*asked) != 3 {
		t.Fatalf("changed mount options did not ask again: %v", *asked)
	}

	confirmForTest(t, "/other/path", []byte("v3"), cfg, "a")
	if len(*asked) != 4 {
		t.Fatalf("approval for one file applied to another: %v", *asked)
	}
}

// TestConfirmProjectTrust_DeclineIsNotRemembered keeps the previous behavior:
// refusing strips the settings for this launch and asks again next time.
func TestConfirmProjectTrust_DeclineIsNotRemembered(t *testing.T) {
	asked, _ := stubTrustPrompt(t, false)
	cfg := &Config{Profiles: map[string]Profile{
		"a": {Launch: LaunchClaude, Mounts: []CustomMount{{Source: "/src", Target: "/dst"}}},
	}}

	p := confirmForTest(t, "/fake/path", []byte("data"), cfg, "a")
	if len(p.Mounts) != 0 {
		t.Errorf("declined mount kept: %v", p.Mounts)
	}
	if p.Launch != LaunchClaude {
		t.Error("safe settings should survive a decline")
	}
	confirmForTest(t, "/fake/path", []byte("data"), cfg, "a")
	if len(*asked) != 2 {
		t.Errorf("decline was remembered: asked %v", *asked)
	}
}

// TestConfirmProjectTrust_DefaultsGateEveryProfile verifies that sensitive
// project defaults, which reach every profile, are asked about for any
// profile launched — including one the project file does not define — and
// that the prompt shows the defaults but not other profiles' settings.
func TestConfirmProjectTrust_DefaultsGateEveryProfile(t *testing.T) {
	asked, shown := stubTrustPrompt(t, false)
	cfg := &Config{
		Defaults: ProfileDefaultsFromProfile(Profile{Env: map[string]string{"TOKEN": "x"}}),
		Profiles: map[string]Profile{
			"other": {Packages: []string{"jq"}},
		},
	}

	// "claude" comes from the builtin config, not the project file.
	p := confirmForTest(t, "/fake/path", []byte("data"), cfg, "claude")
	if len(*asked) != 1 || (*asked)[0] != "claude" {
		t.Fatalf("asked %v, want [claude]", *asked)
	}
	if _, ok := p.Env["TOKEN"]; ok {
		t.Error("declined project default env reached the profile")
	}
	lines := strings.Join((*shown)[0], "\n")
	if !strings.Contains(lines, "TOKEN") {
		t.Errorf("prompt did not show the project default: %q", lines)
	}
	if strings.Contains(lines, "jq") {
		t.Errorf("prompt showed another profile's packages: %q", lines)
	}
}

// TestCarryTrust_RenewsOnlyTheRewrittenProfile verifies that aw's own rewrite
// of the image line keeps the approval of the profile it built, without
// approving another profile's unapproved settings.
func TestCarryTrust_RenewsOnlyTheRewrittenProfile(t *testing.T) {
	stubTrustPrompt(t, true)
	const path = "/fake/project/.aw.yml"
	oldData := []byte("profiles:\n  a:\n    mounts:\n      - source: /src\n        target: /dst\n  b:\n    env:\n      K: v\n")
	newData := []byte("profiles:\n  a:\n    image: aw-build:a\n    mounts:\n      - source: /src\n        target: /dst\n  b:\n    env:\n      K: v\n")

	oldCfg, err := parseQuiet(oldData)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveProfileTrust(path, "a", trustScopeFor(oldCfg, "a").hash); err != nil {
		t.Fatal(err)
	}

	if ok, _ := CanCarryTrust(path, oldData, "a"); !ok {
		t.Fatal("approved profile a should carry trust")
	}
	if ok, _ := CanCarryTrust(path, oldData, "b"); ok {
		t.Fatal("unapproved profile b must not carry trust")
	}
	if err := CarryTrust(path, oldData, newData, "a"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := IsProfileTrusted(path, newData, "a"); !ok {
		t.Error("a should stay trusted after aw wrote its image")
	}
	if ok, _ := IsProfileTrusted(path, newData, "b"); ok {
		t.Error("rewriting a approved b")
	}
	if ok, _ := IsTrustedContent(path, newData); ok {
		t.Error("rewriting a approved the whole file")
	}
}
