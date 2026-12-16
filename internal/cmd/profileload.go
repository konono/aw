package cmd

import (
	"fmt"

	"github.com/konono/aw/v4/internal/profile"
)

// loadConfig loads the merged aw config.
func loadConfig() (*profile.Config, error) {
	cfg, err := profile.Load()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	return cfg, nil
}

// profileLoadOpts are the per-command differences in loading a named profile.
type profileLoadOpts struct {
	// containerFor names the command that needs environment: container
	// (e.g. "build"); empty accepts any environment.
	containerFor string
	// validateNamed also rejects profile names that clash with subcommands.
	validateNamed bool
	// invalidPrefix starts the validation error: "invalid profile" or
	// "profile", as each command has always worded it.
	invalidPrefix string
	// resolveEnvFile reads the profile's env_file entries into its env.
	// aw build leaves them out: the snapshot never receives profile env.
	resolveEnvFile bool
}

// loadCommandProfile returns the named profile as a command runs it, in the
// order every command uses: it must exist; the project's sensitive settings
// are confirmed for this profile only (applied if approved, stripped if
// not); then the result is checked and, if asked, its env_file read.
func loadCommandProfile(cfg *profile.Config, name string, o profileLoadOpts) (profile.Profile, error) {
	if _, ok := cfg.Profiles[name]; !ok {
		return profile.Profile{}, fmt.Errorf("profile %q not found", name)
	}
	p, err := profile.ConfirmProjectTrust(cfg, name)
	if err != nil {
		return profile.Profile{}, err
	}
	if o.containerFor != "" && p.Environment != profile.EnvironmentContainer {
		return profile.Profile{}, fmt.Errorf("profile %q uses environment: %s (%s requires environment: container)", name, p.Environment, o.containerFor)
	}
	validate := profile.Validate
	if o.validateNamed {
		validate = func(p profile.Profile) error { return profile.ValidateNamed(name, p) }
	}
	if err := validate(p); err != nil {
		return profile.Profile{}, fmt.Errorf("%s %q: %w", o.invalidPrefix, name, err)
	}
	if o.resolveEnvFile {
		if err := profile.ResolveEnvFile(&p); err != nil {
			return profile.Profile{}, fmt.Errorf("profile %q: %w", name, err)
		}
	}
	return p, nil
}
