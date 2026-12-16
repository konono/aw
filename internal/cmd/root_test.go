package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	awauth "github.com/konono/aw/v4/internal/auth"
	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
)

func TestBuildStages_DockerClaude(t *testing.T) {
	p := profile.Profile{
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchClaude,
	}
	stages := buildStages(p)

	// container-name + DockerStage + EnvStage + LaunchStage = 4 stages
	want := []string{"container-name", "container", "env", "launch"}
	if len(stages) != len(want) {
		t.Fatalf("got %d stages, want %d", len(stages), len(want))
	}
	for i, name := range want {
		if stages[i].Name() != name {
			t.Errorf("stage[%d] = %q, want %q", i, stages[i].Name(), name)
		}
	}
}

// The workspace segment of the container name comes from WorkDir, which the
// worktree stage rewrites. Naming has to come after it or every worktree of a
// repo is named for the repo.
func TestBuildStages_NamesContainerAfterWorktree(t *testing.T) {
	p := profile.Profile{
		Worktree:    &profile.WorktreeConfig{},
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchClaude,
	}
	stages := buildStages(p)

	var worktreeAt, nameAt = -1, -1
	for i, s := range stages {
		switch s.Name() {
		case "worktree":
			worktreeAt = i
		case "container-name":
			nameAt = i
		}
	}
	if worktreeAt == -1 || nameAt == -1 {
		t.Fatalf("missing stage: worktree at %d, container-name at %d (%v)", worktreeAt, nameAt, stages)
	}
	if nameAt < worktreeAt {
		t.Errorf("container-name at %d runs before worktree at %d", nameAt, worktreeAt)
	}
}

func TestBuildStages_WorktreeHostShell(t *testing.T) {
	p := profile.Profile{
		Worktree:    &profile.WorktreeConfig{},
		Environment: profile.EnvironmentHost,
		Launch:      profile.LaunchShell,
	}
	stages := buildStages(p)

	// Should have WorktreeStage + LaunchStage = 2 stages
	if len(stages) != 2 {
		t.Fatalf("got %d stages, want 2", len(stages))
	}
	if stages[0].Name() != "worktree" {
		t.Errorf("stage[0] = %q, want 'worktree'", stages[0].Name())
	}
	if stages[1].Name() != "launch" {
		t.Errorf("stage[1] = %q, want 'launch'", stages[1].Name())
	}
}

func TestBuildStages_HostClaude(t *testing.T) {
	p := profile.Profile{
		Environment: profile.EnvironmentHost,
		Launch:      profile.LaunchClaude,
	}
	stages := buildStages(p)

	// Should have LaunchStage only = 1 stage
	if len(stages) != 1 {
		t.Fatalf("got %d stages, want 1", len(stages))
	}
	if stages[0].Name() != "launch" {
		t.Errorf("stage[0] = %q, want 'launch'", stages[0].Name())
	}
}

func TestBuildStages_AddsAuthCheckBeforeLaunch(t *testing.T) {
	p := profile.Profile{
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchCodex,
		Auth: &profile.AuthConfig{
			OnLaunch: &profile.OnLaunchAuthConfig{Check: profile.AuthOnLaunchCheckWarn},
		},
	}
	stages := buildStages(p)

	if len(stages) != 5 {
		t.Fatalf("got %d stages, want 5", len(stages))
	}
	if stages[3].Name() != "auth-check" {
		t.Errorf("stage[3] = %q, want 'auth-check'", stages[3].Name())
	}
	if stages[4].Name() != "launch" {
		t.Errorf("stage[4] = %q, want 'launch'", stages[4].Name())
	}
}

func TestRunOnEndIfConfigured_SkipsWhenNoWorktree(t *testing.T) {
	ec := &pipeline.ExecutionContext{
		Profile: profile.Profile{
			Environment: profile.EnvironmentHost,
			Launch:      profile.LaunchShell,
		},
	}
	// Should not panic or error
	runOnEndIfConfigured(ec)
}

func TestRunOnEndIfConfigured_SkipsWhenNoOnEnd(t *testing.T) {
	ec := &pipeline.ExecutionContext{
		Profile: profile.Profile{
			Worktree:    &profile.WorktreeConfig{},
			Environment: profile.EnvironmentHost,
			Launch:      profile.LaunchShell,
		},
		WorktreePath: "/some/path",
	}
	// Should not panic or error
	runOnEndIfConfigured(ec)
}

func TestRunOnEndIfConfigured_SkipsWhenWorktreePathEmpty(t *testing.T) {
	ec := &pipeline.ExecutionContext{
		Profile: profile.Profile{
			Worktree:    &profile.WorktreeConfig{OnEnd: "echo done"},
			Environment: profile.EnvironmentContainer,
			Launch:      profile.LaunchClaude,
		},
		WorktreePath: "",
	}
	// Should not panic or error (WorktreeStage didn't run)
	runOnEndIfConfigured(ec)
}

func TestDescribeProfile(t *testing.T) {
	tests := []struct {
		name    string
		profile profile.Profile
		want    string
	}{
		{
			"container claude",
			profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude},
			"container + claude",
		},
		{
			"worktree host shell",
			profile.Profile{Worktree: &profile.WorktreeConfig{}, Environment: profile.EnvironmentHost, Launch: profile.LaunchShell},
			"worktree + host + shell",
		},
		{
			"container claude with os",
			profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude, OS: profile.OSUBI9},
			"container + claude + os:ubi9",
		},
		{
			"container shell with os ubuntu",
			profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchShell, OS: profile.OSUbuntu2604},
			"container + shell + os:ubuntu2604",
		},
		{
			"container claude with image",
			profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude, Image: "my-image:latest"},
			"container + claude + image:my-image:latest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := profile.Describe(tt.profile)
			if got != tt.want {
				t.Errorf("profile.Describe() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRunCmd_RejectsReservedSelectedProfile keeps the subcommand-name check
// for the launched profile now that aw run no longer validates every profile.
func TestRunCmd_RejectsReservedSelectedProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", home)
	dir := t.TempDir()
	content := "default: build\nprofiles:\n  build:\n    environment: container\n    launch: claude\n"
	if err := os.WriteFile(filepath.Join(dir, ".aw.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	err := (&RunCmd{NoRecord: true}).Run(&PassthroughCmd{})
	if err == nil || !strings.Contains(err.Error(), "conflicts with aw subcommand") {
		t.Fatalf("Run() error = %v, want a subcommand name conflict", err)
	}
}

// The stale official image warning belongs to launches only: aw build and
// aw auth reuse DockerStage and must not print it.
func TestBuildStages_EnablesStaleImageWarningOnlyForLaunch(t *testing.T) {
	p := profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude}

	findDocker := func(stages []pipeline.Stage) *stage.DockerStage {
		for _, s := range stages {
			if ds, ok := s.(*stage.DockerStage); ok {
				return ds
			}
		}
		return nil
	}

	launch := findDocker(buildStages(p))
	if launch == nil || !launch.WarnStaleImage {
		t.Errorf("launch DockerStage = %+v, want WarnStaleImage enabled", launch)
	}
	auth := findDocker(buildAuthStages(p, awauth.ActionLogin))
	if auth == nil || auth.WarnStaleImage {
		t.Errorf("auth DockerStage = %+v, want WarnStaleImage disabled", auth)
	}
	if stage.NewDockerStage().WarnStaleImage {
		t.Error("NewDockerStage() (used by aw build) should not enable WarnStaleImage")
	}
}

// aw auth runs a one-shot container that uses no host features, so its
// DockerStage skips their setup; a launch keeps it.
func TestBuildStages_SkipHostFeaturesOnlyForAuth(t *testing.T) {
	p := profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchClaude}
	for _, s := range buildStages(p) {
		if ds, ok := s.(*stage.DockerStage); ok && ds.SkipHostFeatures {
			t.Error("launch DockerStage should set up host features")
		}
	}
	found := false
	for _, s := range buildAuthStages(p, awauth.ActionLogin) {
		if ds, ok := s.(*stage.DockerStage); ok {
			found = true
			if !ds.SkipHostFeatures {
				t.Error("auth DockerStage should skip host features")
			}
		}
	}
	if !found {
		t.Fatal("auth stages have no DockerStage")
	}
}
