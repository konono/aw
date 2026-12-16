package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
)

func TestResolveImageName_CustomImageSettingsNeedImage(t *testing.T) {
	cases := []struct {
		name string
		p    profile.Profile
		want string
	}{
		{"dockerfile", profile.Profile{Dockerfile: "./Dockerfile.aw"}, "dockerfile"},
		{"ca_cert", profile.Profile{CACert: "/certs/ca.pem"}, "ca_cert"},
		{"container_user", profile.Profile{ContainerUser: "dev"}, "container_user"},
		{"build_env", profile.Profile{BuildEnv: map[string]string{"A": "1"}}, "build_env"},
		{"packages", profile.Profile{Packages: []string{"jq"}}, "packages"},
		{"session_log", profile.Profile{Kubernetes: &profile.KubernetesConfig{SessionLog: true}}, "kubernetes.session_log"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.p.Launch = "claude"
			_, err := resolveImageName("k8s", tc.p)
			if err == nil {
				t.Fatal("expected an error when no image is set")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "aw build k8s --push") {
				t.Errorf("error = %q, want it to name %q and the build command", err, tc.want)
			}

			tc.p.Image = "registry.example/team/aw:1"
			got, err := resolveImageName("k8s", tc.p)
			if err != nil || got != tc.p.Image {
				t.Errorf("with image set: got %q, %v; want %q", got, err, tc.p.Image)
			}
		})
	}
}

func TestResolveImageName_OfficialImageWithoutCustomizations(t *testing.T) {
	for _, user := range []string{"", "agent"} {
		p := profile.Profile{Launch: "claude", ContainerUser: user}
		got, err := resolveImageName("k8s", p)
		if err != nil {
			t.Fatalf("container_user %q: %v", user, err)
		}
		want := stage.OfficialImageName("claude", p.EffectiveOS())
		if got != want {
			t.Errorf("container_user %q: got %q, want %q", user, got, want)
		}
	}
}

// customImageSettings must cover everything that makes a local launch build
// its own image, or a new setting would silently fall back to the official
// image in the cluster. It adds packages, which a local launch installs at
// startup but a Deployment cannot.
func TestCustomImageSettings_CoversImageCustomizations(t *testing.T) {
	profiles := []profile.Profile{
		{},
		{ContainerUser: "agent"},
		{ContainerUser: "dev"},
		{CACert: "/c.pem"},
		{BuildEnv: map[string]string{"A": "1"}},
		{Kubernetes: &profile.KubernetesConfig{}},
		{Kubernetes: &profile.KubernetesConfig{SessionLog: true}},
		{Dockerfile: "./Dockerfile.aw"},
		{Packages: []string{"jq"}},
	}
	for _, p := range profiles {
		got := len(customImageSettings(p)) > 0
		want := stage.HasImageCustomizations(p) || p.Dockerfile != "" || len(p.Packages) > 0
		if got != want {
			t.Errorf("%+v: customImageSettings non-empty = %v, want %v", p, got, want)
		}
	}
}

// The command path: a trusted project profile with packages needs an image,
// and --image wins over the profile's image.
func TestManifestCmd_PackagesNeedImage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", home)

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Skipf("git init failed: %v", err)
	}
	// Explicit secrets keep host credential auto-detection out of the test.
	cfg := `profiles:
  pkgs:
    environment: container
    launch: claude
    packages: [jq]
    kubernetes:
      secrets:
        env: [AW_TEST_UNSET_SECRET]
  pinned:
    environment: container
    launch: claude
    packages: [jq]
    image: registry.example/team/aw:profile
    kubernetes:
      secrets:
        env: [AW_TEST_UNSET_SECRET]
  plain:
    environment: container
    launch: claude
    kubernetes:
      secrets:
        env: [AW_TEST_UNSET_SECRET]
`
	cfgPath := filepath.Join(dir, ".aw.yml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	// Trust the config so packages and image are not stripped by the gate.
	if err := profile.SaveTrust(cfgPath, []byte(cfg)); err != nil {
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

	deploymentImage := func(t *testing.T, m ManifestCmd) string {
		t.Helper()
		m.Output = t.TempDir()
		if err := m.Run(); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		matches, err := filepath.Glob(filepath.Join(m.Output, "*-Deployment.yaml"))
		if err != nil || len(matches) != 1 {
			t.Fatalf("want one Deployment file, got %v (%v)", matches, err)
		}
		data, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "image: "); ok {
				return strings.Trim(v, `"'`)
			}
		}
		t.Fatalf("no image in Deployment:\n%s", data)
		return ""
	}

	t.Run("packages without an image fail", func(t *testing.T) {
		err := (&ManifestCmd{ProfileName: "pkgs", Output: t.TempDir()}).Run()
		if err == nil || !strings.Contains(err.Error(), "packages") {
			t.Fatalf("Run() error = %v, want one naming packages", err)
		}
	})
	t.Run("--image is used with packages", func(t *testing.T) {
		got := deploymentImage(t, ManifestCmd{ProfileName: "pkgs", Image: "registry.example/team/aw:flag"})
		if got != "registry.example/team/aw:flag" {
			t.Errorf("image = %q", got)
		}
	})
	t.Run("profile image is used with packages", func(t *testing.T) {
		if got := deploymentImage(t, ManifestCmd{ProfileName: "pinned"}); got != "registry.example/team/aw:profile" {
			t.Errorf("image = %q", got)
		}
	})
	t.Run("--image wins over the profile image", func(t *testing.T) {
		got := deploymentImage(t, ManifestCmd{ProfileName: "pinned", Image: "registry.example/team/aw:flag"})
		if got != "registry.example/team/aw:flag" {
			t.Errorf("image = %q", got)
		}
	})
	t.Run("no customizations use the official image", func(t *testing.T) {
		want := stage.OfficialImageName("claude", (&profile.Profile{}).EffectiveOS())
		if got := deploymentImage(t, ManifestCmd{ProfileName: "plain"}); got != want {
			t.Errorf("image = %q, want %q", got, want)
		}
	})
}
