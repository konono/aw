package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"

	"github.com/konono/aw/v4/internal/platform"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/version"
)

func TestRenderInitDockerfile_PerOSAndTool(t *testing.T) {
	tests := []struct {
		name     string
		p        profile.Profile
		base     string
		want     []string
		dontWant []string
	}{
		{
			name: "debian13 claude",
			p:    profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude, OS: profile.OSDebian13},
			base: "ghcr.io/konono/aw-claude:debian13",
			want: []string{
				"ARG AW_BASE_IMAGE=ghcr.io/konono/aw-claude:debian13",
				"FROM ${AW_BASE_IMAGE}",
				"apt-get install -y --no-install-recommends",
				"# ビルド: aw build myprof",
				"# 固定するなら例: " + version.Version + "-debian13",
				"USER root",
			},
			dontWant: []string{"dnf "},
		},
		{
			name:     "ubi9 codex uses dnf",
			p:        profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchCodex, OS: profile.OSUBI9},
			base:     "ghcr.io/konono/aw-codex:ubi9",
			want:     []string{"RUN dnf install -y", "dnf clean all", "# dnf にない CLI"},
			dontWant: []string{"apt-get"},
		},
		{
			name: "default os is debian13",
			p:    profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude},
			base: "ghcr.io/konono/aw-claude:debian13",
		},
		{
			name: "shell profile uses the base image",
			p:    profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchShell, OS: profile.OSUBI10},
			base: "ghcr.io/konono/aw-base:ubi10",
			want: []string{"RUN dnf install -y"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			df, base, err := renderInitDockerfile("myprof", tt.p)
			if err != nil {
				t.Fatal(err)
			}
			if base != tt.base {
				t.Errorf("base = %q, want %q", base, tt.base)
			}
			s := string(df)
			for _, w := range tt.want {
				if !strings.Contains(s, w) {
					t.Errorf("missing %q in:\n%s", w, s)
				}
			}
			for _, w := range tt.dontWant {
				if strings.Contains(s, w) {
					t.Errorf("unexpected %q in:\n%s", w, s)
				}
			}
			if !strings.HasSuffix(strings.TrimSpace(s), "USER agent") {
				t.Errorf("should end with USER agent:\n%s", s)
			}
			if strings.Contains(s, "ENTRYPOINT [") || strings.Contains(s, "\nCMD [") {
				t.Errorf("scaffold must not override ENTRYPOINT/CMD:\n%s", s)
			}
		})
	}
}

func TestRenderInitDockerfile_Rejects(t *testing.T) {
	tests := []struct {
		name string
		p    profile.Profile
		want string
	}{
		{"host environment", profile.Profile{Environment: profile.EnvironmentHost, Launch: profile.LaunchClaude}, "environment: container"},
		{"custom container_user", profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude, ContainerUser: "dev"}, "container_user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := renderInitDockerfile("p", tt.p)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

// setupInitDockerfileEnv writes a global config with a default profile and
// changes into an empty work directory.
func setupInitDockerfileEnv(t *testing.T) (workDir string) {
	t.Helper()
	setTestHome(t, t.TempDir())
	cfgDir := platform.ConfigDir()
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfg := "default: claude\nenvironment: container\nos: debian13\nprofiles:\n  claude:\n    launch: claude\n  codex-ubi:\n    launch: codex\n    os: ubi9\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.yml"), []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	workDir = t.TempDir()
	t.Chdir(workDir)
	return workDir
}

func TestInitDockerfile_WritesDefaultProfileToDefaultPath(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if out, err := exec.Command("git", "init", "-q", workDir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}

	var runErr error
	stdout, _ := captureOutput(t, func() { runErr = (&InitDockerfileCmd{Apply: true}).Run(&InitCmd{}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	data, err := os.ReadFile(filepath.Join(workDir, "aw-docker", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "aw-claude:debian13") {
		t.Errorf("unexpected Dockerfile:\n%s", data)
	}
	for _, want := range []string{
		"Wrote aw-docker/Dockerfile (base: ghcr.io/konono/aw-claude:debian13)",
		"Set dockerfile: aw-docker/Dockerfile for profile 'claude'",
		"aw build claude",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout)
		}
	}

	// The written .aw.yml must make the merged profile use the Dockerfile
	// while keeping the rest of the profile from the global config.
	cfg, err := profile.LoadQuiet()
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Profiles["claude"]
	if p.Dockerfile != "aw-docker/Dockerfile" {
		t.Errorf("merged dockerfile = %q, want aw-docker/Dockerfile", p.Dockerfile)
	}
	if p.Launch != profile.LaunchClaude {
		t.Errorf("merged launch = %q, want claude", p.Launch)
	}
}

func TestInitDockerfile_ApplyKeepsExistingProjectConfig(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if out, err := exec.Command("git", "init", "-q", workDir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	existing := "# project settings\nprofiles:\n  codex-ubi:\n    packages: [jq]\n"
	cfgPath := filepath.Join(workDir, ".aw.yml")
	if err := os.WriteFile(cfgPath, []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	var runErr error
	captureOutput(t, func() {
		runErr = (&InitDockerfileCmd{Profile: "codex-ubi", Output: "docker/Dockerfile", Apply: true}).Run(&InitCmd{})
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# project settings", "packages:", "dockerfile: docker/Dockerfile"} {
		if !strings.Contains(string(data), want) {
			t.Errorf(".aw.yml missing %q:\n%s", want, data)
		}
	}
}

func TestInitDockerfile_NoApplyLeavesConfigAlone(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)

	var runErr error
	stdout, _ := captureOutput(t, func() { runErr = (&InitDockerfileCmd{Apply: false}).Run(&InitCmd{}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if _, err := os.Stat(filepath.Join(workDir, ".aw.yml")); !os.IsNotExist(err) {
		t.Errorf(".aw.yml should not be written with --no-apply (stat err: %v)", err)
	}
	if !strings.Contains(stdout, "Add this to .aw.yml") {
		t.Errorf("stdout should show the snippet with --no-apply:\n%s", stdout)
	}
}

func TestInitDockerfile_RejectsInvalidProfile(t *testing.T) {
	tests := []struct {
		name, profileYAML, want string
	}{
		{"unknown launch", "    launch: claud\n", "unknown launch mode"},
		{"unknown os", "    launch: claude\n    os: alpine\n", "unknown os"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir := setupInitDockerfileEnv(t)
			cfg := "environment: container\nprofiles:\n  bad:\n" + tt.profileYAML
			if err := os.WriteFile(filepath.Join(platform.ConfigDir(), "config.yml"), []byte(cfg), 0644); err != nil {
				t.Fatal(err)
			}
			err := (&InitDockerfileCmd{Profile: "bad", Apply: true}).Run(&InitCmd{})
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), `"bad"`) {
				t.Errorf("err = %v, want containing %q and the profile name", err, tt.want)
			}
			if _, err := os.Stat(filepath.Join(workDir, "aw-docker")); !os.IsNotExist(err) {
				t.Error("nothing should be written for an invalid profile")
			}
			if _, err := os.Stat(filepath.Join(workDir, ".aw.yml")); !os.IsNotExist(err) {
				t.Error(".aw.yml should not be written for an invalid profile")
			}
		})
	}
}

func TestInitDockerfile_ProfileAndOutput(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)

	var runErr error
	stdout, _ := captureOutput(t, func() {
		runErr = (&InitDockerfileCmd{Profile: "codex-ubi", Output: "docker/custom/Dockerfile"}).Run(&InitCmd{})
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	data, err := os.ReadFile(filepath.Join(workDir, "docker", "custom", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "aw-codex:ubi9") || !strings.Contains(string(data), "dnf install") {
		t.Errorf("unexpected Dockerfile:\n%s", data)
	}
	// Outside a git repository the path for .aw.yml is absolute.
	if !strings.Contains(stdout, "dockerfile: ") || !strings.Contains(stdout, "aw build codex-ubi") {
		t.Errorf("unexpected stdout:\n%s", stdout)
	}
}

func TestInitDockerfile_ExistingFileNeedsForce(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)
	path := filepath.Join(workDir, "aw-docker", "Dockerfile")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var runErr error
	_, stderr := captureOutput(t, func() { runErr = (&InitDockerfileCmd{}).Run(&InitCmd{}) })
	if runErr == nil {
		t.Fatal("expected an error for an existing file")
	}
	if !strings.Contains(stderr, "--force") {
		t.Errorf("stderr should mention --force: %q", stderr)
	}
	if data, _ := os.ReadFile(path); string(data) != "mine\n" {
		t.Errorf("existing file was modified: %q", data)
	}

	captureOutput(t, func() { runErr = (&InitDockerfileCmd{}).Run(&InitCmd{Force: true}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "FROM ${AW_BASE_IMAGE}") {
		t.Errorf("--force should overwrite: %q", data)
	}
}

func TestInitDockerfile_UnknownProfile(t *testing.T) {
	setupInitDockerfileEnv(t)
	err := (&InitDockerfileCmd{Profile: "nope"}).Run(&InitCmd{})
	if err == nil || !strings.Contains(err.Error(), `"nope" not found`) {
		t.Errorf("err = %v", err)
	}
}

func TestParseInit_DefaultsToConfigAndAcceptsDockerfile(t *testing.T) {
	tests := []struct {
		args    []string
		command string
	}{
		{[]string{"init"}, "init config"},
		{[]string{"init", "--force"}, "init config"},
		{[]string{"init", "dockerfile"}, "init dockerfile"},
		{[]string{"init", "dockerfile", "codex", "-o", "x/Dockerfile", "--force"}, "init dockerfile <profile>"},
	}
	for _, tt := range tests {
		t.Run(joinArgs(tt.args), func(t *testing.T) {
			parser := newTestParser(t)
			ctx, err := parser.Parse(tt.args)
			if err != nil {
				t.Fatal(err)
			}
			if got := ctx.Command(); got != tt.command {
				t.Errorf("command = %q, want %q", got, tt.command)
			}
		})
	}
}

func TestParseInitDockerfile_ApplyDefaultsOn(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{[]string{"init", "dockerfile"}, true},
		{[]string{"init", "dockerfile", "--no-apply"}, false},
	} {
		var cli CLI
		parser, err := kong.New(&cli, kong.Name("aw"), kong.Exit(func(int) {}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.Parse(tt.args); err != nil {
			t.Fatal(err)
		}
		if cli.Init.Dockerfile.Apply != tt.want {
			t.Errorf("%v: Apply = %v, want %v", tt.args, cli.Init.Dockerfile.Apply, tt.want)
		}
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
}

func writeGlobalConfig(t *testing.T, cfg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(platform.ConfigDir(), "config.yml"), []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestInitDockerfile_NotesPinnedImageWithoutApply(t *testing.T) {
	setupInitDockerfileEnv(t)
	writeGlobalConfig(t, "environment: container\nprofiles:\n  pinned:\n    launch: claude\n    image: ghcr.io/konono/aw-claude:6.0.1-debian12\n")

	var runErr error
	stdout, _ := captureOutput(t, func() { runErr = (&InitDockerfileCmd{Profile: "pinned"}).Run(&InitCmd{}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if !strings.Contains(stdout, "also sets image:") {
		t.Errorf("stdout should note the pinned image:\n%s", stdout)
	}
}

// A global image is dropped by the merge once the project profile sets
// dockerfile:, so no note is needed after apply.
func TestInitDockerfile_NoNoteWhenApplyReplacesInheritedImage(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)
	gitInit(t, workDir)
	writeGlobalConfig(t, "environment: container\nprofiles:\n  pinned:\n    launch: claude\n    image: ghcr.io/konono/aw-claude:6.0.1-debian12\n")

	var runErr error
	stdout, _ := captureOutput(t, func() { runErr = (&InitDockerfileCmd{Profile: "pinned", Apply: true}).Run(&InitCmd{}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if strings.Contains(stdout, "also sets image:") {
		t.Errorf("no note expected once the inherited image is replaced:\n%s", stdout)
	}
}

// image: in an untrusted project profile is hidden from the safe view, but
// it stays next to the new dockerfile: and wins at launch, so it must be
// noted (without showing the untrusted value).
func TestInitDockerfile_NotesUntrustedProjectImage(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)
	gitInit(t, workDir)
	projectCfg := "profiles:\n  claude:\n    image: example.com/untrusted:1\n"
	cfgPath := filepath.Join(workDir, ".aw.yml")
	if err := os.WriteFile(cfgPath, []byte(projectCfg), 0644); err != nil {
		t.Fatal(err)
	}

	var runErr error
	stdout, _ := captureOutput(t, func() { runErr = (&InitDockerfileCmd{Apply: true}).Run(&InitCmd{}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "image: example.com/untrusted:1") || !strings.Contains(string(data), "dockerfile: aw-docker/Dockerfile") {
		t.Errorf(".aw.yml should keep image and gain dockerfile:\n%s", data)
	}
	if !strings.Contains(stdout, "also sets image:") {
		t.Errorf("stdout should note the project image:\n%s", stdout)
	}
	if strings.Contains(stdout, "example.com/untrusted") {
		t.Errorf("the untrusted image value must not be shown:\n%s", stdout)
	}
}

// -o pointing into another repository must not be written as a path relative
// to that repository: aw resolves it from the current project's root.
func TestInitDockerfile_OutputInOtherRepoIsAbsolute(t *testing.T) {
	workDir := setupInitDockerfileEnv(t)
	gitInit(t, workDir)
	otherRepo := t.TempDir()
	gitInit(t, otherRepo)
	out := filepath.Join(otherRepo, "aw-docker", "Dockerfile")

	var runErr error
	captureOutput(t, func() { runErr = (&InitDockerfileCmd{Output: out, Apply: true}).Run(&InitCmd{}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	data, err := os.ReadFile(filepath.Join(workDir, ".aw.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "dockerfile: "+filepath.ToSlash(out)) && !strings.Contains(string(data), "dockerfile: "+out) {
		t.Errorf(".aw.yml should hold the absolute path %s:\n%s", out, data)
	}
}
