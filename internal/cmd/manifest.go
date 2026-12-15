package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/distribution/reference"
	"github.com/konono/aw/v4/internal/manifest"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
	"github.com/konono/aw/v4/internal/toolinfo"
)

// Run generates Kubernetes manifests for a profile.
func (m *ManifestCmd) Run() error {
	cfg, err := profile.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	if _, ok := cfg.Profiles[m.ProfileName]; !ok {
		return fmt.Errorf("profile %q not found", m.ProfileName)
	}
	p, err := profile.ConfirmProjectTrust(cfg, m.ProfileName)
	if err != nil {
		return err
	}

	if p.Environment != profile.EnvironmentContainer {
		return fmt.Errorf("profile %q uses environment: %s (manifest requires environment: container)", m.ProfileName, p.Environment)
	}

	// Validate only the profile being rendered (see BuildCmd.Run).
	if err := profile.Validate(p); err != nil {
		return fmt.Errorf("profile %q: %w", m.ProfileName, err)
	}
	if err := profile.ResolveEnvFile(&p); err != nil {
		return fmt.Errorf("profile %q: %w", m.ProfileName, err)
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("getting home directory: %w", err)
	}

	imageName := m.Image
	if imageName == "" {
		var err error
		imageName, err = resolveImageName(m.ProfileName, p)
		if err != nil {
			return err
		}
	}

	opts := manifest.Options{
		Profile:      p,
		ProfileName:  m.ProfileName,
		InstanceName: m.Name,
		ImageName:    imageName,
		HomeDir:      homeDir,
	}

	resources, err := manifest.Generate(opts)
	if err != nil {
		return fmt.Errorf("generating manifests: %w", err)
	}

	output := manifest.RenderAll(resources)

	hasSecrets := false
	for _, r := range resources {
		if r.Kind == "Secret" {
			hasSecrets = true
			break
		}
	}
	if hasSecrets {
		fmt.Fprintln(os.Stderr, "Warning: generated manifests contain credentials from this host.")
		fmt.Fprintln(os.Stderr, "         Do not commit the Secret YAML to version control.")
	}

	if m.Output != "" {
		if err := os.MkdirAll(m.Output, 0755); err != nil {
			return fmt.Errorf("creating output directory: %w", err)
		}
		for _, r := range resources {
			filename := fmt.Sprintf("%s-%s.yaml", r.Name, r.Kind)
			path := filepath.Join(m.Output, filename)
			if err := os.WriteFile(path, r.YAML, 0644); err != nil {
				return fmt.Errorf("writing %s: %w", path, err)
			}
			fmt.Fprintf(os.Stderr, "Wrote %s\n", path)
		}
		return nil
	}

	_, err = os.Stdout.Write(output)
	return err
}

func resolveImageName(profileName string, p profile.Profile) (string, error) {
	if p.Image != "" {
		return p.Image, nil
	}

	// Settings that a local launch bakes into a locally built image. The
	// cluster cannot pull that image, and the official image lacks them, so
	// falling back to it would silently drop them.
	if settings := customImageSettings(p); len(settings) > 0 {
		return "", fmt.Errorf("%s requires a custom image, but no image is set.\n"+
			"  The official image does not include these settings.\n"+
			"  Run 'aw build %s --push --registry <registry>' first, or set 'image:' in the profile or use '--image'",
			strings.Join(settings, ", "), profileName)
	}

	tool := toolinfo.ImageTool(p.EffectiveTool())
	official := stage.OfficialImageName(tool, p.EffectiveOS())

	if p.Kubernetes != nil && p.Kubernetes.Registry != "" {
		return replaceImageRegistry(official, p.Kubernetes.Registry), nil
	}

	return official, nil
}

// customImageSettings lists, in a fixed order, the profile settings that the
// official image does not carry into a Deployment: everything that makes a
// local launch build its own image (see stage.HasImageCustomizations), plus
// packages. A local launch installs packages at startup, but the Deployment
// has no such step, so they too need an image that already contains them.
func customImageSettings(p profile.Profile) []string {
	var settings []string
	if p.Dockerfile != "" {
		settings = append(settings, "dockerfile")
	}
	if p.CACert != "" {
		settings = append(settings, "ca_cert")
	}
	if p.ContainerUser != "" && p.ContainerUser != "agent" {
		settings = append(settings, "container_user")
	}
	if len(p.BuildEnv) > 0 {
		settings = append(settings, "build_env")
	}
	if len(p.Packages) > 0 {
		settings = append(settings, "packages")
	}
	if p.Kubernetes != nil && p.Kubernetes.SessionLog {
		settings = append(settings, "kubernetes.session_log")
	}
	return settings
}

// replaceImageRegistry replaces the registry prefix of an image reference.
// e.g. "ghcr.io/konono/aw-claude:v1-debian12" with registry "ghcr.io/myorg"
// becomes "ghcr.io/myorg/aw-claude:v1-debian12".
func replaceImageRegistry(imageName, registry string) string {
	ref, err := reference.ParseNormalizedNamed(imageName)
	if err != nil {
		return registry + "/" + imageName
	}
	refPath := reference.Path(ref)
	if idx := strings.LastIndex(refPath, "/"); idx >= 0 {
		refPath = refPath[idx+1:]
	}
	result := registry + "/" + refPath
	if tagged, ok := ref.(reference.Tagged); ok {
		result += ":" + tagged.Tag()
	}
	return result
}
