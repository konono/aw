package cmd

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/konono/aw/v4/internal/gitroot"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
	"github.com/konono/aw/v4/internal/toolinfo"
	"github.com/konono/aw/v4/internal/version"
)

//go:embed embed/Dockerfile.init.tmpl
var initDockerfileTmpl string

// defaultInitDockerfilePath is a dedicated directory because the directory
// holding the Dockerfile becomes the whole build context.
const defaultInitDockerfilePath = "aw-docker/Dockerfile"

// Run writes a custom Dockerfile scaffold based on the profile's official image.
func (d *InitDockerfileCmd) Run(parent *InitCmd) error {
	cfg, err := profile.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	name := d.Profile
	if name == "" {
		name = cfg.Default
	}
	if name == "" {
		return fmt.Errorf("no profile given and no default profile is set")
	}
	p, ok := cfg.Profiles[name]
	if !ok {
		return fmt.Errorf("profile %q not found", name)
	}
	// Load does not validate profiles, so an unknown launch or os would
	// otherwise turn into the wrong or a nonexistent base image.
	if err := profile.Validate(p); err != nil {
		return fmt.Errorf("profile %q: %w", name, err)
	}

	df, base, err := renderInitDockerfile(name, p)
	if err != nil {
		return err
	}

	out := d.Output
	if out == "" {
		out = defaultInitDockerfilePath
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", out, err)
	}
	if _, err := os.Stat(absOut); err == nil {
		if !parent.Force {
			fmt.Fprintf(os.Stderr, "%s already exists. Use --force to overwrite.\n", out)
			return ExitError{Code: 1}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking %s: %w", out, err)
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0755); err != nil {
		return fmt.Errorf("creating directory for %s: %w", out, err)
	}
	if err := os.WriteFile(absOut, df, 0644); err != nil {
		return fmt.Errorf("writing %s: %w", out, err)
	}

	fmt.Printf("Wrote %s (base: %s)\n", out, base)

	dockerfilePath := configDockerfilePath(absOut)
	if d.Apply {
		configPath := profile.ProjectConfigPath()
		if configPath == "" {
			return fmt.Errorf("finding the project config to update. Pass --no-apply to only write the Dockerfile")
		}
		err := updateProfileInConfig(configPath, name, func(_, target *yaml.Node) {
			setYAMLMapValue(target, "dockerfile", dockerfilePath)
		})
		if err != nil {
			return fmt.Errorf("updating %s: %w", configPath, err)
		}
		fmt.Printf("Set dockerfile: %s for profile '%s' in %s\n", dockerfilePath, name, configPath)
	} else {
		fmt.Printf("\nAdd this to .aw.yml to use it:\n\n  profiles:\n    %s:\n      dockerfile: %s\n", name, dockerfilePath)
	}
	if profileKeepsImage(name) {
		fmt.Printf("\nNote: profile '%s' also sets image:, which launches use instead of the Dockerfile until you run aw build.\n", name)
	}
	fmt.Printf("\nBuild the image with:\n\n  aw build %s\n", name)
	return nil
}

// profileKeepsImage reports whether the merged profile still sets image:
// (after any dockerfile: written above), in which case launches keep using
// that image until aw build replaces it. The untrusted view is read only to
// answer yes or no; its values are never used or shown.
func profileKeepsImage(name string) bool {
	cfg, err := profile.LoadQuiet()
	if err != nil {
		return false
	}
	return cfg.Profiles[name].Image != ""
}

// renderInitDockerfile renders the scaffold for profile p and returns it with
// the base image it builds FROM.
func renderInitDockerfile(name string, p profile.Profile) (df []byte, baseImage string, err error) {
	if p.Environment != profile.EnvironmentContainer {
		return nil, "", fmt.Errorf("profile %q uses environment: %s (a Dockerfile requires environment: container)", name, p.Environment)
	}
	if u := p.EffectiveContainerUser(); u != "agent" {
		return nil, "", fmt.Errorf("profile %q sets container_user: %s, but the official images only have the agent user", name, u)
	}
	osTemplate := p.EffectiveOS()
	tool := toolinfo.ImageTool(p.EffectiveTool())
	repo := fmt.Sprintf("%s/aw-%s", stage.OfficialImageRegistry, tool)
	baseImage = fmt.Sprintf("%s:%s", repo, osTemplate)

	t, err := template.New("Dockerfile.init").Parse(initDockerfileTmpl)
	if err != nil {
		return nil, "", fmt.Errorf("parsing Dockerfile template: %w", err)
	}
	var buf bytes.Buffer
	err = t.Execute(&buf, struct {
		Profile       string
		BaseImage     string
		PinnedExample string
		DNF           bool
	}{
		Profile:       name,
		BaseImage:     baseImage,
		PinnedExample: fmt.Sprintf("%s-%s", version.Version, osTemplate),
		DNF:           osTemplate == profile.OSUBI9 || osTemplate == profile.OSUBI10,
	})
	if err != nil {
		return nil, "", fmt.Errorf("rendering Dockerfile template: %w", err)
	}
	return buf.Bytes(), baseImage, nil
}

// configDockerfilePath returns the path to write as dockerfile: in .aw.yml.
// aw resolves a relative dockerfile from the git root of the directory it is
// run in, so the path is made relative to the current project's git root.
// Outside a git repository, or for a file outside the project, it stays
// absolute.
func configDockerfilePath(absPath string) string {
	root, err := gitroot.FindRoot()
	if err != nil {
		return absPath
	}
	// git prints the resolved path (e.g. /private/var on macOS), so resolve
	// symlinks on our side too before taking the relative path.
	resolved := absPath
	if dir, err := filepath.EvalSymlinks(filepath.Dir(absPath)); err == nil {
		resolved = filepath.Join(dir, filepath.Base(absPath))
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return absPath
	}
	return filepath.ToSlash(rel)
}
