package cmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/docker"
	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
)

func TestBuildApplyFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{"default applies", []string{"build", "dev"}, true},
		{"explicit --apply", []string{"build", "dev", "--apply"}, true},
		{"--no-apply opts out", []string{"build", "dev", "--no-apply"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cli CLI
			parser, err := kong.New(&cli, kong.Name("aw"), kong.Exit(func(int) {}))
			if err != nil {
				t.Fatalf("kong.New: %v", err)
			}
			if _, err := parser.Parse(tt.args); err != nil {
				t.Fatalf("parse %v: %v", tt.args, err)
			}
			if cli.Build.Apply != tt.want {
				t.Fatalf("Apply = %v, want %v", cli.Build.Apply, tt.want)
			}
		})
	}
}

func TestParseBuildIncludes(t *testing.T) {
	t.Run("valid single", func(t *testing.T) {
		inc, err := parseBuildIncludes([]string{"./certs:/usr/local/share/ca-certificates"})
		if err != nil {
			t.Fatalf("error: %v", err)
		}
		if len(inc) != 1 {
			t.Fatalf("len = %d, want 1", len(inc))
		}
		if inc[0].Src != "./certs" || inc[0].Dst != "/usr/local/share/ca-certificates" {
			t.Fatalf("got %+v", inc[0])
		}
	})

	t.Run("valid multiple", func(t *testing.T) {
		inc, err := parseBuildIncludes([]string{"./a:/a", "./b:/b"})
		if err != nil {
			t.Fatalf("error: %v", err)
		}
		if len(inc) != 2 {
			t.Fatalf("len = %d, want 2", len(inc))
		}
	})

	t.Run("bad format no colon", func(t *testing.T) {
		_, err := parseBuildIncludes([]string{"nodelimiter"})
		if err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("bad format empty src", func(t *testing.T) {
		_, err := parseBuildIncludes([]string{":/dst"})
		if err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("bad format empty dst", func(t *testing.T) {
		_, err := parseBuildIncludes([]string{"src:"})
		if err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("empty list", func(t *testing.T) {
		inc, err := parseBuildIncludes(nil)
		if err != nil {
			t.Fatalf("error: %v", err)
		}
		if len(inc) != 0 {
			t.Fatalf("len = %d, want 0", len(inc))
		}
	})
}

func TestMergeBuildFields(t *testing.T) {
	t.Run("nil config", func(t *testing.T) {
		inc, env := mergeBuildFields(nil, nil, nil)
		if len(inc) != 0 {
			t.Errorf("includes should be empty, got %v", inc)
		}
		if len(env) != 0 {
			t.Errorf("env should be empty, got %v", env)
		}
	})

	t.Run("config only", func(t *testing.T) {
		cfg := &profile.BuildConfig{
			Include: []profile.BuildInclude{{Src: "./a", Dst: "/a"}},
			Env:     map[string]string{"X": "1"},
		}
		inc, env := mergeBuildFields(nil, nil, cfg)
		if len(inc) != 1 || inc[0].Src != "./a" {
			t.Errorf("includes = %v, want [{./a /a}]", inc)
		}
		if env["X"] != "1" {
			t.Errorf("env[X] = %q, want %q", env["X"], "1")
		}
	})

	t.Run("cli overrides config env", func(t *testing.T) {
		cfg := &profile.BuildConfig{
			Env: map[string]string{"A": "from-config", "B": "keep"},
		}
		_, env := mergeBuildFields(nil, map[string]string{"A": "from-cli"}, cfg)
		if env["A"] != "from-cli" {
			t.Errorf("env[A] = %q, want %q (cli should override)", env["A"], "from-cli")
		}
		if env["B"] != "keep" {
			t.Errorf("env[B] = %q, want %q (should be preserved)", env["B"], "keep")
		}
	})

	t.Run("cli and config includes combine", func(t *testing.T) {
		cfg := &profile.BuildConfig{
			Include: []profile.BuildInclude{{Src: "./from-config", Dst: "/config"}},
		}
		inc, _ := mergeBuildFields([]profile.BuildInclude{{Src: "./from-cli", Dst: "/cli"}}, nil, cfg)
		if len(inc) != 2 {
			t.Errorf("includes len = %d, want 2 (config + cli)", len(inc))
		}
	})
}

func TestComputeBuildImageName(t *testing.T) {
	emptyDir := t.TempDir()

	name := computeBuildImageName("claude", "ghcr.io/konono/aw-claude:3.5.0-debian12", nil, nil, emptyDir)
	if !strings.HasPrefix(name, "aw-build:claude-") {
		t.Errorf("expected prefix 'aw-build:claude-', got %q", name)
	}
	parts := strings.SplitN(name, "-", 3)
	if len(parts) < 3 {
		t.Fatalf("expected 'aw-build:claude-<hash>', got %q", name)
	}
	hash := parts[2]
	if len(hash) != 12 {
		t.Errorf("hash should be 12 chars, got %d (%q)", len(hash), hash)
	}

	name2 := computeBuildImageName("claude", "ghcr.io/konono/aw-claude:3.5.0-debian12", nil, nil, emptyDir)
	if name != name2 {
		t.Errorf("same inputs should produce same name: %q != %q", name, name2)
	}

	name3 := computeBuildImageName("claude", "different-base:image", nil, nil, emptyDir)
	if name == name3 {
		t.Errorf("different base images should produce different names")
	}

	name4 := computeBuildImageName("claude", "ghcr.io/konono/aw-claude:3.5.0-debian12",
		[]profile.BuildInclude{{Src: "./certs", Dst: "/certs"}}, nil, emptyDir)
	if name == name4 {
		t.Errorf("different includes should produce different names")
	}

	name5 := computeBuildImageName("claude", "ghcr.io/konono/aw-claude:3.5.0-debian12",
		nil, map[string]string{"HTTP_PROXY": "http://proxy:8080"}, emptyDir)
	if name == name5 {
		t.Errorf("different env vars should produce different names")
	}

	name6 := computeBuildImageName("my/custom profile", "base:img", nil, nil, emptyDir)
	if strings.ContainsAny(name6[strings.Index(name6, ":")+1:], "/ ") {
		t.Errorf("profile name with special chars should be sanitized in tag, got %q", name6)
	}

	t.Run("different workspace files produce different names", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		if err := os.WriteFile(filepath.Join(dirA, "mise.toml"), []byte("[tools]\nnode = \"20\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirB, "mise.toml"), []byte("[tools]\npython = \"3.12\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		nameA := computeBuildImageName("claude", "base:img", nil, nil, dirA)
		nameB := computeBuildImageName("claude", "base:img", nil, nil, dirB)
		if nameA == nameB {
			t.Errorf("different workspace mise.toml should produce different names")
		}
	})

	// The snapshot installs what mise.lock and its sidecars pin, so changing
	// only them must not reuse the tag of an image with other versions.
	t.Run("mise lockfiles are part of the name", func(t *testing.T) {
		dir := t.TempDir()
		write := func(name, content string) {
			t.Helper()
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
		}
		write("mise.toml", "[tools]\njq = \"1\"\n")
		noLock := computeBuildImageName("claude", "base:img", nil, nil, dir)

		// Workspaces without lockfiles keep their old names.
		const toml = "[tools]\njq = \"1\"\n"
		sum := sha256.Sum256([]byte("base:img\nclaude\nworkspace:mise.toml:" + toml))
		if want := fmt.Sprintf("aw-build:claude-%x", sum[:6]); noLock != want {
			t.Errorf("name without a lockfile = %q, want the unchanged %q", noLock, want)
		}

		write("mise.lock", "[[tools.jq]]\nversion = \"1.7.1\"\n")
		lockA := computeBuildImageName("claude", "base:img", nil, nil, dir)
		write("mise.lock", "[[tools.jq]]\nversion = \"1.8.2\"\n")
		lockB := computeBuildImageName("claude", "base:img", nil, nil, dir)
		if noLock == lockA || lockA == lockB {
			t.Errorf("changing only mise.lock must change the name: %q, %q, %q", noLock, lockA, lockB)
		}

		write(".mise/locks/npm/a.json", "{\"v\":1}")
		sideA := computeBuildImageName("claude", "base:img", nil, nil, dir)
		write(".mise/locks/npm/a.json", "{\"v\":2}")
		sideB := computeBuildImageName("claude", "base:img", nil, nil, dir)
		if sideA == lockB || sideA == sideB {
			t.Errorf("changing only a lock sidecar must change the name: %q, %q, %q", lockB, sideA, sideB)
		}
	})
}

func TestHasWorkspaceFiles(t *testing.T) {
	t.Run("empty dir", func(t *testing.T) {
		dir := t.TempDir()
		if hasWorkspaceFiles(dir) {
			t.Error("should return false for empty dir")
		}
	})

	for _, name := range []string{"mise.toml", ".mise.toml", "packages.txt"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), []byte("test"), 0644); err != nil {
				t.Fatal(err)
			}
			if !hasWorkspaceFiles(dir) {
				t.Errorf("should return true when %s exists", name)
			}
		})
	}
}

func buildInputsEC(dir string, p profile.Profile) *pipeline.ExecutionContext {
	return &pipeline.ExecutionContext{Profile: p, OrigWorkDir: dir}
}

func TestHasBuildInputs(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		dir := t.TempDir()
		if hasBuildInputs(buildInputsEC(dir, profile.Profile{}), nil, nil) {
			t.Error("should return false with no inputs")
		}
	})

	t.Run("pinned image alone is not a build input", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{Image: "local/custom:latest"}
		if hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return false: there is nothing to bake onto the pinned image")
		}
	})

	t.Run("workspace file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
		if !hasBuildInputs(buildInputsEC(dir, profile.Profile{}), nil, nil) {
			t.Error("should return true with workspace file")
		}
	})

	// A lockfile pins versions but installs nothing without a config.
	t.Run("mise lockfiles alone are not build inputs", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "mise.lock"), []byte("[[tools.jq]]\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, ".mise", "locks"), 0755); err != nil {
			t.Fatal(err)
		}
		if hasBuildInputs(buildInputsEC(dir, profile.Profile{}), nil, nil) {
			t.Error("mise.lock / .mise/locks alone should not make a build necessary")
		}
	})

	t.Run("includes", func(t *testing.T) {
		dir := t.TempDir()
		if !hasBuildInputs(buildInputsEC(dir, profile.Profile{}), []profile.BuildInclude{{Src: "./a", Dst: "/a"}}, nil) {
			t.Error("should return true with includes")
		}
	})

	t.Run("env vars", func(t *testing.T) {
		dir := t.TempDir()
		if !hasBuildInputs(buildInputsEC(dir, profile.Profile{}), nil, map[string]string{"K": "V"}) {
			t.Error("should return true with env vars")
		}
	})

	t.Run("profile packages", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{Packages: []string{"jq"}}
		if !hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return true with profile packages")
		}
	})

	t.Run("build config includes via merged params", func(t *testing.T) {
		dir := t.TempDir()
		incl := []profile.BuildInclude{{Src: "./certs", Dst: "/certs"}}
		env := map[string]string{"HTTP_PROXY": "http://proxy:8080"}
		if !hasBuildInputs(buildInputsEC(dir, profile.Profile{}), incl, env) {
			t.Error("should return true with merged build config includes and env")
		}
	})

	t.Run("build_env", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{BuildEnv: map[string]string{"GITHUB_TOKEN": "xxx"}}
		if !hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return true with build_env")
		}
	})

	t.Run("profile dockerfile", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{Dockerfile: "docker/Dockerfile.custom"}
		if !hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return true with profile dockerfile")
		}
	})

	t.Run("build_env from cli build-arg merge", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{}
		p.BuildEnv = map[string]string{"HTTP_PROXY": "http://proxy:8080"}
		if !hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return true when BuildEnv is set via CLI --build-arg merge")
		}
	})

	// These three need Dockerfile layers, so they must not fall through to the
	// official image. hasBuildInputs defers to stage.HasBuildCustomizations so
	// the two predicates cannot drift apart.
	t.Run("ca_cert", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{CACert: "certs/corp-ca.pem"}
		if !hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return true with ca_cert")
		}
	})

	t.Run("non-default container_user", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{ContainerUser: "dev"}
		if !hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return true with a non-default container_user")
		}
	})

	t.Run("default container_user is not a build input", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{ContainerUser: "agent"}
		if hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return false: agent is what the official image already uses")
		}
	})

	t.Run("mount_zellij", func(t *testing.T) {
		dir := t.TempDir()
		mountZellij := true
		p := profile.Profile{MountZellij: &mountZellij}
		if hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return false: the official image already ships zellij, panecom and aw-sockrelay")
		}
	})

	t.Run("kubernetes session_log", func(t *testing.T) {
		dir := t.TempDir()
		p := profile.Profile{Kubernetes: &profile.KubernetesConfig{SessionLog: true}}
		if !hasBuildInputs(buildInputsEC(dir, p), nil, nil) {
			t.Error("should return true with kubernetes.session_log")
		}
	})
}

func TestPrepareBuildProfile(t *testing.T) {
	t.Run("image preserved when no dockerfile and no no-cache", func(t *testing.T) {
		p := profile.Profile{Image: "my-image:latest"}
		prepareBuildProfile(&p, false)
		if p.Image != "my-image:latest" {
			t.Error("image should be preserved")
		}
	})

	t.Run("image cleared with dockerfile", func(t *testing.T) {
		p := profile.Profile{Image: "my-image:latest", Dockerfile: "Dockerfile"}
		prepareBuildProfile(&p, false)
		if p.Image != "" {
			t.Error("image should be cleared when dockerfile is set")
		}
	})

	t.Run("image cleared with no-cache", func(t *testing.T) {
		p := profile.Profile{Image: "my-image:latest"}
		prepareBuildProfile(&p, true)
		if p.Image != "" {
			t.Error("image should be cleared when no-cache is true")
		}
	})

	t.Run("skip flags cleared", func(t *testing.T) {
		tr := true
		p := profile.Profile{SkipMiseInstall: &tr}
		prepareBuildProfile(&p, false)
		if p.SkipMiseInstall != nil {
			t.Error("SkipMiseInstall should be nil")
		}
	})

	t.Run("no-cache sets image pull policy to build", func(t *testing.T) {
		p := profile.Profile{}
		prepareBuildProfile(&p, true)
		if p.ImagePullPolicy != profile.ImagePullPolicyBuild {
			t.Errorf("ImagePullPolicy should be 'build', got %q", p.ImagePullPolicy)
		}
	})
}

func TestPrepareBuildImageSelection_PackagesUseTemplate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "packages.txt"), []byte("gcc\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ec := &pipeline.ExecutionContext{
		OrigWorkDir: dir,
		Profile: profile.Profile{
			Image:           "ghcr.io/team/base:latest",
			ImagePullPolicy: profile.ImagePullPolicyAuto,
		},
	}
	prepareBuildImageSelection(ec)
	if ec.Profile.Image != "" || ec.Profile.ImagePullPolicy != profile.ImagePullPolicyBuild {
		t.Fatalf("aw build must bake packages into a template image, got image=%q policy=%q", ec.Profile.Image, ec.Profile.ImagePullPolicy)
	}
}

func TestBuildCmd_Validate_BuildArgAWPrefix(t *testing.T) {
	b := BuildCmd{
		ProfileName: "test",
		NoCache:     true,
		BuildArg:    map[string]string{"AW_FOO": "bar"},
	}
	err := b.Validate()
	if err == nil {
		t.Fatal("expected error for AW_* prefix build arg")
	}
	if !strings.Contains(err.Error(), "AW_FOO") {
		t.Errorf("error should mention the key, got: %v", err)
	}

	b.BuildArg = map[string]string{"GITHUB_TOKEN": "xxx"}
	if err := b.Validate(); err != nil {
		t.Errorf("non-AW_ key should pass validation: %v", err)
	}
}

func TestApplyBuildResult(t *testing.T) {
	// aw save pins the toggle because the container it commits already has its
	// tools installed. aw build passes nil; see TestApplyBuildResult_NilToggle.
	skipTrue, skipFalse := true, false

	t.Run("adds image to profile with apt", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte(`# comment
profiles:
  dev:
    launch: shell
`), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc123", &skipTrue); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		if !strings.Contains(content, "image: aw-build:dev-abc123") {
			t.Errorf("config should contain image, got:\n%s", content)
		}
		// A profile with no toggle yet gets the current key, not the
		// deprecated skip_mise_install.
		if !strings.Contains(content, "mise_install: false") {
			t.Errorf("config should contain mise_install: false, got:\n%s", content)
		}
		if strings.Contains(content, "skip_mise_install") {
			t.Errorf("the deprecated key should not be introduced, got:\n%s", content)
		}
		if strings.Contains(content, "skip_devbox_install") {
			t.Errorf("apt mode should not write skip_devbox_install, got:\n%s", content)
		}
		if !strings.Contains(content, "# comment") {
			t.Error("comment should be preserved")
		}
	})

	t.Run("updates existing image", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte(`profiles:
  dev:
    launch: shell
    image: old-image:123
`), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-new456", &skipTrue); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		if !strings.Contains(content, "image: aw-build:dev-new456") {
			t.Errorf("image should be updated, got:\n%s", content)
		}
		if strings.Contains(content, "old-image") {
			t.Error("old image should be replaced")
		}
	})

	t.Run("creates profile if not in file", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte(`profiles:
  shell:
    launch: shell
`), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "newprofile", "aw-build:newprofile-abc", &skipTrue); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		if !strings.Contains(content, "newprofile") {
			t.Errorf("new profile should be added, got:\n%s", content)
		}
		if !strings.Contains(content, "image: aw-build:newprofile-abc") {
			t.Errorf("image should be set, got:\n%s", content)
		}
		if !strings.Contains(content, "launch: shell") {
			t.Error("existing profile should be preserved")
		}
	})

	t.Run("creates profiles section if missing", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte(`default: claude
`), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-456", &skipTrue); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		if !strings.Contains(content, "profiles") {
			t.Errorf("profiles section should be created, got:\n%s", content)
		}
		if !strings.Contains(content, "image: aw-build:dev-456") {
			t.Errorf("image should be set, got:\n%s", content)
		}
	})

	t.Run("apt mode removes stale skip_devbox_install", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte(`profiles:
  dev:
    launch: shell
    image: old:123
    skip_devbox_install: true
    skip_mise_install: true
`), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-new", &skipTrue); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		if strings.Contains(content, "skip_devbox_install") {
			t.Errorf("apt mode should remove stale skip_devbox_install, got:\n%s", content)
		}
		if !strings.Contains(content, "skip_mise_install: true") {
			t.Errorf("skip_mise_install should remain true, got:\n%s", content)
		}
	})

	t.Run("no-snapshot clears skip flags", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte(`profiles:
  dev:
    launch: shell
    image: old:123
    skip_devbox_install: true
    skip_mise_install: true
`), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-new", &skipFalse); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		if strings.Contains(content, "skip_devbox_install: true") {
			t.Errorf("skip_devbox_install should be false, got:\n%s", content)
		}
		if strings.Contains(content, "skip_mise_install: true") {
			t.Errorf("skip_mise_install should be false, got:\n%s", content)
		}
	})

	t.Run("creates new file when not exists", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, ".aw.yml")

		if err := applyBuildResult(cfgPath, "claude", "aw-build:claude-abc123", &skipTrue); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("file should be created: %v", err)
		}
		content := string(data)
		if !strings.Contains(content, "aw-build:claude-abc123") {
			t.Errorf("config should contain image name, got:\n%s", content)
		}
		if !strings.Contains(content, "claude") {
			t.Errorf("config should contain profile name, got:\n%s", content)
		}
		cfg, err := profile.Parse(data)
		if err != nil {
			t.Fatalf("created file should be valid YAML: %v", err)
			return
		}
		p, ok := cfg.Profiles["claude"]
		if !ok {
			t.Fatalf("profile 'claude' should exist in created config")
			return
		}
		if p.Image != "aw-build:claude-abc123" {
			t.Errorf("image = %q, want %q", p.Image, "aw-build:claude-abc123")
		}
	})
}

// aw run validates the whole config before doing anything; build and manifest
// are entered directly, so they validate the profile they act on. Without that
// a config carrying a removed key reaches the build unchecked.
func TestBuildAndManifest_ValidateTargetProfile(t *testing.T) {
	dir := t.TempDir()
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Skipf("git init failed: %v", err)
	}
	cfg := `profiles:
  legacy:
    environment: container
    launch: claude
    package_manager: devbox
  fine:
    environment: container
    launch: claude
`
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	t.Run("build rejects the legacy profile", func(t *testing.T) {
		b := BuildCmd{ProfileName: "legacy"}
		err := b.Run()
		if err == nil {
			t.Fatal("expected build to reject package_manager: devbox")
		}
		if !strings.Contains(err.Error(), "package_manager") {
			t.Errorf("error should name package_manager, got: %v", err)
		}
	})

	t.Run("manifest rejects the legacy profile", func(t *testing.T) {
		m := ManifestCmd{ProfileName: "legacy"}
		err := m.Run()
		if err == nil {
			t.Fatal("expected manifest to reject package_manager: devbox")
		}
		if !strings.Contains(err.Error(), "package_manager") {
			t.Errorf("error should name package_manager, got: %v", err)
		}
	})

	// An unrelated legacy profile must not block a healthy one: aw-manager's
	// .aw.yml carries one, and its `aw manifest k8s-claude` has to keep working
	// until that config is cleaned up.
	t.Run("manifest accepts a healthy profile alongside it", func(t *testing.T) {
		m := ManifestCmd{ProfileName: "fine", Output: t.TempDir()}
		if err := m.Run(); err != nil {
			t.Fatalf("healthy profile should not be blocked: %v", err)
		}
	})
}

func TestRenderSnapshotScript_MiseFingerprint(t *testing.T) {
	cenv := containerenv.Default()

	t.Run("bakes the fingerprint in", func(t *testing.T) {
		script, err := renderSnapshotScript(cenv, "sha256:abc123")
		if err != nil {
			t.Fatalf("renderSnapshotScript() error = %v", err)
		}
		if !strings.Contains(script, "printf '%s\\n' 'sha256:abc123' > /home/agent/.aw_mise_fingerprint") {
			t.Errorf("script should write the fingerprint:\n%s", script)
		}
	})

	t.Run("writes nothing when there is no fingerprint", func(t *testing.T) {
		script, err := renderSnapshotScript(cenv, "")
		if err != nil {
			t.Fatalf("renderSnapshotScript() error = %v", err)
		}
		if strings.Contains(script, "printf '%s\\n' '' >") {
			t.Errorf("an empty fingerprint must not be written:\n%s", script)
		}
	})

	t.Run("always clears whatever the base image recorded", func(t *testing.T) {
		for _, fp := range []string{"sha256:abc123", ""} {
			script, err := renderSnapshotScript(cenv, fp)
			if err != nil {
				t.Fatalf("renderSnapshotScript() error = %v", err)
			}
			if !strings.Contains(script, "rm -f /home/agent/.aw_mise_fingerprint") {
				t.Errorf("fingerprint %q: script must drop an inherited fingerprint:\n%s", fp, script)
			}
		}
	})
}

// TestRenderSnapshotScript_MiseInstallInWorkspace covers #209: mise install
// runs in the workspace (so config_root in hooks and tasks points at the
// project), honors mise.lock without writing to the read-only mount, and no
// longer goes through a temporary copy.
func TestRenderSnapshotScript_MiseInstallInWorkspace(t *testing.T) {
	cenv := containerenv.Default()
	script, err := renderSnapshotScript(cenv, "")
	if err != nil {
		t.Fatalf("renderSnapshotScript() error = %v", err)
	}

	for _, want := range []string{
		`printf -v WORKSPACE_Q '%q' "$WORKSPACE"`,
		`cd $WORKSPACE_Q && mise install`,
		`export MISE_TRUSTED_CONFIG_PATHS=%q`,
		`if [ -f "$WORKSPACE/mise.lock" ]; then
      MISE_LOCK_ENV="export MISE_LOCKED=1"
    else
      MISE_LOCK_ENV="export MISE_LOCKFILE=false"`,
		`cp "$MISE_TOML" ` + cenv.Home + `/.config/mise/config.toml`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script is missing %q", want)
		}
	}
	if strings.Contains(script, "aw-snapshot-work") {
		t.Error("script still installs from a temporary copy of mise.toml")
	}
}

func TestApplyBuildResult_NilToggle(t *testing.T) {
	// aw build leaves the install toggle to the entrypoint's fingerprint
	// check, and must not overwrite an explicit opt-out while doing so.
	t.Run("leaves an explicit mise_install alone", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte("profiles:\n  dev:\n    launch: claude\n    mise_install: false\n"), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc", nil); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		out, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		got := string(out)
		if !strings.Contains(got, "image: aw-build:dev-abc") {
			t.Errorf("image should be written:\n%s", got)
		}
		if !strings.Contains(got, "mise_install: false") {
			t.Errorf("the user's opt-out must survive:\n%s", got)
		}
		// Writing skip_mise_install next to mise_install makes the next
		// profile.Validate fail: the two keys are mutually exclusive.
		if strings.Contains(got, "skip_mise_install") {
			t.Errorf("aw build must not add skip_mise_install:\n%s", got)
		}
	})

	t.Run("adds no toggle to a profile without one", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte("profiles:\n  dev:\n    launch: claude\n"), 0644); err != nil {
			t.Fatal(err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc", nil); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		out, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "mise_install") {
			t.Errorf("aw build should not pin an install toggle:\n%s", out)
		}
	})
}

func TestSetMiseInstallToggle_KeyChoice(t *testing.T) {
	// The two keys are mutually exclusive in profile.Validate, so a write must
	// never leave both behind.
	t.Run("updates the deprecated key in place", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte("profiles:\n  dev:\n    skip_mise_install: false\n"), 0644); err != nil {
			t.Fatal(err)
		}

		skip := true
		if err := applyBuildResult(cfgPath, "dev", "img:1", &skip); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		if !strings.Contains(content, "skip_mise_install: true") {
			t.Errorf("the existing key should be updated, got:\n%s", content)
		}
		if strings.Contains(content, "mise_install: false") {
			t.Errorf("a second, mutually exclusive key must not appear, got:\n%s", content)
		}
	})

	t.Run("honours a deprecated key set as a top-level default", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.yml")
		if err := os.WriteFile(cfgPath, []byte("skip_mise_install: true\nprofiles:\n  dev:\n    launch: shell\n"), 0644); err != nil {
			t.Fatal(err)
		}

		skip := true
		if err := applyBuildResult(cfgPath, "dev", "img:1", &skip); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}

		data, _ := os.ReadFile(cfgPath)
		content := string(data)
		// Top-level keys are inline profile defaults, so a profile-level
		// mise_install would collide with them after the merge.
		if strings.Contains(content, "mise_install: false") {
			t.Errorf("should not add a key that collides with the top-level default, got:\n%s", content)
		}
	})
}

// fakeDockerClient records what aw build asks the runtime to do.
type fakeDockerClient struct {
	docker.Client

	imageExists   bool
	imageExistsFn func(string) (bool, error)
	pullErr       error

	existsCalls []string
	pullCalls   []string
	saveCalls   []string
	tagCalls    []string
	pushCalls   []string
}

func (f *fakeDockerClient) ImageExists(_ context.Context, imageName string) (bool, error) {
	f.existsCalls = append(f.existsCalls, imageName)
	if f.imageExistsFn != nil {
		return f.imageExistsFn(imageName)
	}
	return f.imageExists, nil
}

func (f *fakeDockerClient) Pull(_ context.Context, imageName string) error {
	f.pullCalls = append(f.pullCalls, imageName)
	return f.pullErr
}

func (f *fakeDockerClient) Save(_ context.Context, imageName, outputPath string) error {
	f.saveCalls = append(f.saveCalls, imageName+"->"+outputPath)
	return nil
}

func (f *fakeDockerClient) Tag(_ context.Context, source, target string) error {
	f.tagCalls = append(f.tagCalls, source+"->"+target)
	return nil
}

func (f *fakeDockerClient) Push(_ context.Context, imageName string) error {
	f.pushCalls = append(f.pushCalls, imageName)
	return nil
}

// A pinned image with nothing to bake in still has to exist locally before
// --save tars it or --push retags it.
func TestImageWithoutBuildInputs_PinnedImageIsResolved(t *testing.T) {
	const pinned = "ghcr.io/myorg/base:v1"
	tarPath := "out.tar"

	t.Run("local image is used without pulling", func(t *testing.T) {
		client := &fakeDockerClient{imageExists: true}
		b := &BuildCmd{ProfileName: "dev", Save: &tarPath}

		img, reused, err := b.imageWithoutBuildInputs(context.Background(), profile.Profile{Image: pinned}, client)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if img != pinned || !reused {
			t.Fatalf("got (%q, %v), want (%q, true)", img, reused, pinned)
		}
		if len(client.existsCalls) != 1 {
			t.Errorf("the image should be checked before --save, got %v", client.existsCalls)
		}
		if len(client.pullCalls) != 0 {
			t.Errorf("a local image should not be pulled, got %v", client.pullCalls)
		}
	})

	t.Run("remote-only image is pulled", func(t *testing.T) {
		client := &fakeDockerClient{imageExists: false}
		b := &BuildCmd{ProfileName: "dev", Save: &tarPath}

		img, _, err := b.imageWithoutBuildInputs(context.Background(), profile.Profile{Image: pinned}, client)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if img != pinned {
			t.Fatalf("image = %q, want %q", img, pinned)
		}
		if len(client.pullCalls) != 1 || client.pullCalls[0] != pinned {
			t.Errorf("the pinned image should be pulled, got %v", client.pullCalls)
		}
	})

	t.Run("pull failure is fatal and does not fall back", func(t *testing.T) {
		client := &fakeDockerClient{imageExists: false, pullErr: errors.New("manifest unknown")}
		b := &BuildCmd{ProfileName: "dev", Save: &tarPath}

		img, _, err := b.imageWithoutBuildInputs(context.Background(), profile.Profile{Image: pinned}, client)
		if err == nil {
			t.Fatal("a missing pinned image must fail rather than silently save a different one")
		}
		if img != "" {
			t.Errorf("image = %q, want empty on failure", img)
		}
		if !strings.Contains(err.Error(), pinned) {
			t.Errorf("error should name the image, got: %v", err)
		}
		// Falling back here would tar the official image under the user's name.
		if strings.Contains(err.Error(), stage.OfficialImageRegistry) {
			t.Errorf("must not switch to the official image, got: %v", err)
		}
	})

	t.Run("image_pull_policy never fails instead of pulling", func(t *testing.T) {
		client := &fakeDockerClient{imageExists: false}
		b := &BuildCmd{ProfileName: "dev", Save: &tarPath}
		p := profile.Profile{Image: pinned, ImagePullPolicy: profile.ImagePullPolicyNever}

		if _, _, err := b.imageWithoutBuildInputs(context.Background(), p, client); err == nil {
			t.Fatal("image_pull_policy: never must not pull")
		}
		if len(client.pullCalls) != 0 {
			t.Errorf("no pull should happen, got %v", client.pullCalls)
		}
	})

	t.Run("image_pull_policy always pulls without checking locally", func(t *testing.T) {
		client := &fakeDockerClient{imageExists: true}
		b := &BuildCmd{ProfileName: "dev", Push: true}
		p := profile.Profile{Image: pinned, ImagePullPolicy: profile.ImagePullPolicyAlways}

		if _, _, err := b.imageWithoutBuildInputs(context.Background(), p, client); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(client.existsCalls) != 0 {
			t.Errorf("always should skip the local check, got %v", client.existsCalls)
		}
		if len(client.pullCalls) != 1 {
			t.Errorf("always should pull, got %v", client.pullCalls)
		}
	})

	t.Run("no save or push leaves the registry alone", func(t *testing.T) {
		client := &fakeDockerClient{imageExists: false}
		b := &BuildCmd{ProfileName: "dev", Apply: true}

		img, reused, err := b.imageWithoutBuildInputs(context.Background(), profile.Profile{Image: pinned}, client)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if img != pinned || !reused {
			t.Fatalf("got (%q, %v), want (%q, true)", img, reused, pinned)
		}
		// Nothing consumes the image here: the config keeps the name it
		// already had, so a pull would be pure cost.
		if len(client.pullCalls) != 0 || len(client.existsCalls) != 0 {
			t.Errorf("no runtime calls expected, got exists=%v pull=%v", client.existsCalls, client.pullCalls)
		}
	})
}

// TestApplyBuildResultCarriesTrust verifies that writing the built image into
// a config does not force the user to approve a line aw itself added, while an
// unvetted config with sensitive fields is left untrusted.
func TestApplyBuildResultCarriesTrust(t *testing.T) {
	// No sensitive fields, so loading it never prompts and never records a hash.
	const safeConfig = "profiles:\n  dev:\n    launch: claude\n"
	// mounts is sensitive, so this one only gets a hash once the user approves.
	const sensitiveConfig = "profiles:\n  dev:\n    launch: claude\n    mounts:\n      - source: ~/.aws\n        target: /aws\n"

	setup := func(t *testing.T, content string) string {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("APPDATA", home)
		cfgPath := filepath.Join(t.TempDir(), ".aw.yml")
		if content != "" {
			if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
				t.Fatalf("writing config file: %v", err)
			}
		}
		return cfgPath
	}

	trustedFor := func(t *testing.T, cfgPath, name string) bool {
		t.Helper()
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("reading config file: %v", err)
		}
		ok, err := profile.IsProfileTrusted(cfgPath, data, name)
		if err != nil {
			t.Fatalf("IsProfileTrusted() error = %v", err)
		}
		return ok
	}
	trustedAfter := func(t *testing.T, cfgPath string) bool {
		t.Helper()
		return trustedFor(t, cfgPath, "dev")
	}

	t.Run("approved config stays trusted", func(t *testing.T) {
		cfgPath := setup(t, sensitiveConfig)
		if err := profile.SaveTrust(cfgPath, []byte(sensitiveConfig)); err != nil {
			t.Fatalf("SaveTrust() error = %v", err)
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc123", nil); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}
		if !trustedAfter(t, cfgPath) {
			t.Error("config is no longer trusted after aw wrote the image into it")
		}
	})

	t.Run("config with nothing sensitive needs no approval", func(t *testing.T) {
		cfgPath := setup(t, safeConfig)

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc123", nil); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}
		if !trustedAfter(t, cfgPath) {
			t.Error("a config that never had anything to approve should not start prompting")
		}
	})

	t.Run("unapproved sensitive config stays untrusted", func(t *testing.T) {
		cfgPath := setup(t, sensitiveConfig)

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc123", nil); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}
		if trustedAfter(t, cfgPath) {
			t.Error("an unvetted config was trusted without the user approving it")
		}
	})

	t.Run("profile approved on its own stays trusted, others stay unapproved", func(t *testing.T) {
		const twoProfiles = sensitiveConfig + "  other:\n    launch: claude\n    env:\n      TOKEN: x\n"
		cfgPath := setup(t, twoProfiles)
		// Record a per-profile approval of dev only (what aw run stores when
		// the user approves dev). The unapproved oldData keeps CarryTrust from
		// granting a whole-file approval.
		if err := profile.CarryTrust(cfgPath, []byte(sensitiveConfig), []byte(twoProfiles), "dev"); err != nil {
			t.Fatalf("CarryTrust() error = %v", err)
		}
		if !trustedFor(t, cfgPath, "dev") || trustedFor(t, cfgPath, "other") {
			t.Fatal("setup: want dev approved and other not")
		}

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc123", nil); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}
		if !trustedFor(t, cfgPath, "dev") {
			t.Error("dev is no longer trusted after aw wrote the image into it")
		}
		if trustedFor(t, cfgPath, "other") {
			t.Error("building dev approved another profile's settings")
		}
	})

	t.Run("config created by aw is trusted", func(t *testing.T) {
		cfgPath := setup(t, "")

		if err := applyBuildResult(cfgPath, "dev", "aw-build:dev-abc123", nil); err != nil {
			t.Fatalf("applyBuildResult() error = %v", err)
		}
		if !trustedAfter(t, cfgPath) {
			t.Error("a config whose entire content aw authored should not need approval")
		}
	})
}

// snapshotClient fakes the runtime calls runSnapshot makes.
type snapshotClient struct {
	docker.Client

	commitEnv docker.CommitEnv
	envErr    error
	changes   [][]string
	removed   []string
	runs      []docker.RunConfig
}

func (s *snapshotClient) RunOneShot(_ context.Context, rc docker.RunConfig) (string, error) {
	s.runs = append(s.runs, rc)
	return "aw-snapshot-test", nil
}

func (s *snapshotClient) InspectCommitEnv(_ context.Context, _ string) (docker.CommitEnv, error) {
	return s.commitEnv, s.envErr
}

func (s *snapshotClient) Commit(_ context.Context, _, _ string, changes []string) error {
	s.changes = append(s.changes, changes)
	return nil
}

func (s *snapshotClient) RemoveContainer(_ context.Context, id string) error {
	s.removed = append(s.removed, id)
	return nil
}

// The snapshot image keeps the base image's environment plus the build env;
// the variables the snapshot container ran with are not committed.
func TestRunSnapshot_CommitsOnlyImageAndBuildEnv(t *testing.T) {
	const secret = "AW-RUNTIME-SECRET-MARKER"
	ec := &pipeline.ExecutionContext{OrigWorkDir: t.TempDir(), DockerImage: "base:1"}
	client := &snapshotClient{commitEnv: docker.CommitEnv{
		Container: []string{"PATH=/usr/bin", "AW_INCLUDE_0_DST=" + secret, "BUILD_VAR=from-build"},
		Image:     []string{"PATH=/usr/bin"},
	}}
	envVars := map[string]string{"BUILD_VAR": "from-build"}

	if err := runSnapshot(client, ec, profile.Profile{}, nil, envVars, containerenv.Default(), "aw-build:test"); err != nil {
		t.Fatal(err)
	}
	if len(client.changes) != 1 {
		t.Fatalf("expected one commit, got %d", len(client.changes))
	}
	changes := client.changes[0]
	for _, want := range []string{`ENV AW_INCLUDE_0_DST=""`, "ENV BUILD_VAR=from-build"} {
		if !slices.Contains(changes, want) {
			t.Errorf("changes %q missing %q", changes, want)
		}
	}
	for _, c := range changes {
		if strings.Contains(c, secret) {
			t.Errorf("runtime value passed to commit: %q", c)
		}
	}
}

func TestRunSnapshot_CommitEnvFailureAborts(t *testing.T) {
	for name, client := range map[string]*snapshotClient{
		"inspect fails": {envErr: errors.New("inspect failed")},
		"empty name":    {commitEnv: docker.CommitEnv{Container: []string{"=" + secretMarker}}},
		"no separator":  {commitEnv: docker.CommitEnv{Container: []string{secretMarker}}},
	} {
		t.Run(name, func(t *testing.T) {
			ec := &pipeline.ExecutionContext{OrigWorkDir: t.TempDir(), DockerImage: "base:1"}
			err := runSnapshot(client, ec, profile.Profile{}, nil, nil, containerenv.Default(), "aw-build:test")
			if err == nil {
				t.Fatal("expected the snapshot to fail")
			}
			if strings.Contains(err.Error(), secretMarker) {
				t.Errorf("error leaks the entry value: %v", err)
			}
			if len(client.changes) != 0 {
				t.Errorf("Commit must not be called, got %v", client.changes)
			}
			if len(client.removed) != 1 {
				t.Errorf("the snapshot container should be removed, got %v", client.removed)
			}
		})
	}
}

// The snapshot container's config ends up in container_config on Docker's
// classic image store, which aw save confirms but aw build does not. That
// holds only while the snapshot container gets no profile env: just the
// include destinations.
func TestRunSnapshot_PassesOnlyIncludeDestinations(t *testing.T) {
	src := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := profile.Profile{Env: map[string]string{"API_KEY": secretMarker}}
	ec := &pipeline.ExecutionContext{
		OrigWorkDir: t.TempDir(),
		DockerImage: "base:1",
		Profile:     p,
		EnvVars:     map[string]string{"API_KEY": secretMarker},
	}
	includes := []profile.BuildInclude{{Src: src, Dst: "~/file.txt"}}
	client := &snapshotClient{}
	if err := runSnapshot(client, ec, p, includes, map[string]string{"BUILD_VAR": "b"}, containerenv.Default(), "aw-build:test"); err != nil {
		t.Fatal(err)
	}
	if len(client.runs) != 1 {
		t.Fatalf("expected one snapshot run, got %d", len(client.runs))
	}
	got := client.runs[0].EnvVars
	want := map[string]string{"AW_INCLUDE_0_DST": "~/file.txt"}
	if !maps.Equal(got, want) {
		t.Errorf("snapshot env = %v, want %v", got, want)
	}
}

// buildResolverSpy stands in for the DockerStage aw build resolves its image
// with, and stops the build right after.
type buildResolverSpy struct{ calls int }

var errStopBuild = errors.New("stop after resolving the image")

func (b *buildResolverSpy) ResolveImage(_ context.Context, ec *pipeline.ExecutionContext) error {
	b.calls++
	return errStopBuild
}

// With something to bake in, aw build resolves only the image (no staging,
// mounts or host setup such as the SSH tunnel) before its snapshot run.
func TestBuildCmd_ResolvesImageOnly(t *testing.T) {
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
	content := "profiles:\n  dev:\n    environment: container\n    launch: claude\n"
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// A workspace file is a build input that needs no project trust.
	if err := os.WriteFile(filepath.Join(dir, "packages.txt"), []byte("jq\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	spy := &buildResolverSpy{}
	orig := newBuildImageResolver
	newBuildImageResolver = func() buildImageResolver { return spy }
	t.Cleanup(func() { newBuildImageResolver = orig })

	err = (&BuildCmd{ProfileName: "dev"}).Run()
	if !errors.Is(err, errStopBuild) {
		t.Fatalf("Run() error = %v, want the spy's error", err)
	}
	if spy.calls != 1 {
		t.Errorf("ResolveImage calls = %d, want 1", spy.calls)
	}
}
