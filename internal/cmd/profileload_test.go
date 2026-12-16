package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konono/aw/v4/internal/profile"
)

func TestLoadCommandProfile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.env")
	envFile := filepath.Join(t.TempDir(), "ok.env")
	if err := os.WriteFile(envFile, []byte("FROM_FILE=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &profile.Config{Profiles: map[string]profile.Profile{
		"box":     {Environment: profile.EnvironmentContainer, Launch: profile.LaunchShell},
		"host":    {Environment: profile.EnvironmentHost, Launch: profile.LaunchShell},
		"bad":     {Environment: profile.EnvironmentContainer, Launch: "nope"},
		"build":   {Environment: profile.EnvironmentContainer, Launch: profile.LaunchShell},
		"envfile": {Environment: profile.EnvironmentContainer, Launch: profile.LaunchShell, EnvFile: profile.StringList{envFile}},
		"nofile":  {Environment: profile.EnvironmentContainer, Launch: profile.LaunchShell, EnvFile: profile.StringList{missing}},
	}}

	tests := []struct {
		name    string
		profile string
		opts    profileLoadOpts
		wantErr string
	}{
		{"found", "box", profileLoadOpts{invalidPrefix: "invalid profile"}, ""},
		{"not found", "none", profileLoadOpts{invalidPrefix: "invalid profile"}, `profile "none" not found`},
		{"container required", "host", profileLoadOpts{containerFor: "build", invalidPrefix: "profile"}, `profile "host" uses environment: host (build requires environment: container)`},
		{"host allowed", "host", profileLoadOpts{invalidPrefix: "invalid profile"}, ""},
		{"invalid prefix", "bad", profileLoadOpts{invalidPrefix: "invalid profile"}, `invalid profile "bad": `},
		{"plain prefix", "bad", profileLoadOpts{containerFor: "build", invalidPrefix: "profile"}, `profile "bad": `},
		{"reserved name named", "build", profileLoadOpts{validateNamed: true, invalidPrefix: "invalid profile"}, `invalid profile "build": `},
		{"reserved name unnamed", "build", profileLoadOpts{invalidPrefix: "profile"}, ""},
		{"env_file skipped", "nofile", profileLoadOpts{containerFor: "build", invalidPrefix: "profile"}, ""},
		{"env_file read", "nofile", profileLoadOpts{invalidPrefix: "invalid profile", resolveEnvFile: true}, `profile "nofile": `},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadCommandProfile(cfg, tt.profile, tt.opts)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want prefix %q", err, tt.wantErr)
			}
		})
	}

	p, err := loadCommandProfile(cfg, "envfile", profileLoadOpts{invalidPrefix: "invalid profile", resolveEnvFile: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Env["FROM_FILE"] != "1" {
		t.Errorf("Env[FROM_FILE] = %q, want 1 (env_file not read)", p.Env["FROM_FILE"])
	}
}
