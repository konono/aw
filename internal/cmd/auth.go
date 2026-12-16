package cmd

import (
	"context"
	"fmt"
	"maps"

	awauth "github.com/konono/aw/v4/internal/auth"
	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
)

type authTarget struct {
	Name            string
	ExplicitProfile bool
}

func runAuthAction(action awauth.Action, tool, profileFlag string) error {
	target := authTarget{Name: tool}
	if profileFlag != "" {
		target.Name = profileFlag
		target.ExplicitProfile = true
	}

	if target.Name == "" {
		return fmt.Errorf("tool name is required")
	}

	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	p, resolvedName, err := resolveAuthTarget(cfg, target)
	if err != nil {
		return err
	}

	ec, err := buildExecutionContext(resolvedName, p)
	if err != nil {
		return err
	}

	stages := buildAuthStages(p, action)
	pipe := pipeline.New(stages...)
	return pipe.Execute(context.Background(), ec)
}

// Run handles auth login.
func (a *AuthLoginCmd) Run() error {
	return runAuthAction(awauth.ActionLogin, a.Tool, a.Profile)
}

// Run handles auth logout.
func (a *AuthLogoutCmd) Run() error {
	return runAuthAction(awauth.ActionLogout, a.Tool, a.Profile)
}

// Run handles auth status.
func (a *AuthStatusCmd) Run() error {
	return runAuthAction(awauth.ActionStatus, a.Tool, a.Profile)
}

// Run handles the login alias (delegates to auth login).
func (l *LoginCmd) Run() error {
	return runAuthAction(awauth.ActionLogin, l.Tool, l.Profile)
}

func loadConfig() (*profile.Config, error) {
	cfg, err := profile.Load()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	return cfg, nil
}

func loadExplicitProfile(cfg *profile.Config, profileName string) (profile.Profile, string, error) {
	if _, ok := cfg.Profiles[profileName]; !ok {
		return profile.Profile{}, "", fmt.Errorf("profile %q not found", profileName)
	}
	p, err := profile.ConfirmProjectTrust(cfg, profileName)
	if err != nil {
		return profile.Profile{}, "", err
	}

	if err := profile.Validate(p); err != nil {
		return profile.Profile{}, "", fmt.Errorf("invalid profile %q: %w", profileName, err)
	}
	if err := profile.ResolveEnvFile(&p); err != nil {
		return profile.Profile{}, "", fmt.Errorf("profile %q: %w", profileName, err)
	}

	return p, profileName, nil
}

func resolveAuthTarget(cfg *profile.Config, target authTarget) (profile.Profile, string, error) {
	if target.ExplicitProfile {
		return loadExplicitProfile(cfg, target.Name)
	}

	switch target.Name {
	case "claude", "codex", "opencode", "cursor":
		return buildToolAuthProfile(cfg, target.Name)
	default:
		return loadExplicitProfile(cfg, target.Name)
	}
}

// buildToolAuthProfile builds the minimal profile `aw auth <tool>` runs. A
// profile of the same name is not used (that is what --profile is for), and
// neither are env, mounts or host features from the defaults. What the
// defaults say about the image is kept, so the login runs in the image the
// user's profiles use: the OS, runtime and user, and for a corporate proxy
// the CA certificate and build env, or an image or Dockerfile of their own
// with its pull policy. Packages are left out: logging in needs none.
//
// cfg comes from profile.Load, whose defaults hold only what the user has
// approved; project defaults still awaiting trust are not applied here.
func buildToolAuthProfile(cfg *profile.Config, tool string) (profile.Profile, string, error) {
	p := profile.Profile{
		Environment: profile.EnvironmentContainer,
		OS:          profile.OSDebian13,
	}
	if cfg != nil {
		d := cfg.Defaults
		// Merged the way profiles inherit defaults, so an image or Dockerfile
		// replaces the OS rather than conflicting with it.
		p = profile.MergeProfile(p, profile.Profile{
			OS:               d.OS,
			Image:            d.Image,
			Dockerfile:       d.Dockerfile,
			ImagePullPolicy:  d.ImagePullPolicy,
			ContainerRuntime: d.ContainerRuntime,
			ContainerUser:    d.ContainerUser,
			CACert:           d.CACert,
			BuildEnv:         maps.Clone(d.BuildEnv),
		})
	}

	switch tool {
	case "claude":
		p.Launch = profile.LaunchClaude
	case "codex":
		p.Launch = profile.LaunchCodex
	case "opencode":
		p.Launch = profile.LaunchOpenCode
	case "cursor":
		p.Launch = profile.LaunchCursor
	default:
		return profile.Profile{}, "", fmt.Errorf("unknown tool %q", tool)
	}

	if err := profile.Validate(p); err != nil {
		return profile.Profile{}, "", err
	}
	return p, tool, nil
}

func buildAuthStages(p profile.Profile, action awauth.Action) []pipeline.Stage {
	var stages []pipeline.Stage
	if p.Environment == profile.EnvironmentContainer {
		ds := stage.NewDockerStage()
		ds.SkipHostFeatures = true
		stages = append(stages, ds, &stage.EnvStage{})
	}
	stages = append(stages, &stage.AuthStage{Action: action})
	return stages
}
