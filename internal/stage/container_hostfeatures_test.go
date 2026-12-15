package stage

import (
	"context"
	"slices"
	"testing"

	"github.com/konono/aw/v4/internal/mount"
	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
)

// hostFeatureProfile turns on every feature that needs host-side setup.
func hostFeatureProfile() profile.Profile {
	on := true
	return profile.Profile{
		Environment:        profile.EnvironmentContainer,
		Launch:             profile.LaunchClaude,
		Image:              "test-image:latest",
		SSHAgentForwarding: &on,
		MountContainerSock: &on,
		MountZellij:        &on,
		GhToken:            &on,
	}
}

// hostSetupSpy records whether DockerStage asked for the host setup, so a
// test fails even when the setup itself would have failed quietly.
type hostSetupSpy struct{ calls int }

func (h *hostSetupSpy) setup(ec *pipeline.ExecutionContext) (string, string) {
	h.calls++
	ec.SSHAgentReady = true
	ec.ContainerSockReady = true
	return "/tmp/spy-agent.sock", "/tmp/spy-container.sock"
}

func TestDockerStage_SkipHostFeatures(t *testing.T) {
	spy := &hostSetupSpy{}
	mb := &mockMountBuilder{}
	syncer := &mockConfigSyncer{}
	s := &DockerStage{
		DockerClient:     &mockDockerClient{available: true, imageExists: true},
		ConfigSyncer:     syncer,
		MountBuilder:     mb,
		SkipHostFeatures: true,
		hostSetup:        spy.setup,
	}
	ec := &pipeline.ExecutionContext{Profile: hostFeatureProfile(), HomeDir: t.TempDir(), WorkDir: t.TempDir()}

	if err := s.Run(context.Background(), ec); err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if spy.calls != 0 {
		t.Errorf("host setup was called %d times, want none", spy.calls)
	}
	if mb.lastOpts.SSHAgentForwarding || mb.lastOpts.MountContainerSock || mb.lastOpts.SSHAuthSock != "" || mb.lastOpts.ContainerSockPath != "" {
		t.Errorf("mount options still ask for host sockets: %+v", mb.lastOpts)
	}
	// The tool config is still staged and mounted: auth writes credentials there.
	if !syncer.syncCalled || mb.lastOpts.ToolStageDir == "" || mb.lastOpts.ToolContainerDir == "" {
		t.Errorf("tool config should still be staged and mounted: sync=%v opts=%+v", syncer.syncCalled, mb.lastOpts)
	}
}

func TestDockerStage_HostFeaturesByDefault(t *testing.T) {
	spy := &hostSetupSpy{}
	mb := &mockMountBuilder{}
	s := &DockerStage{
		DockerClient: &mockDockerClient{available: true, imageExists: true},
		ConfigSyncer: &mockConfigSyncer{},
		MountBuilder: mb,
		hostSetup:    spy.setup,
	}
	ec := &pipeline.ExecutionContext{Profile: hostFeatureProfile(), HomeDir: t.TempDir(), WorkDir: t.TempDir()}

	if err := s.Run(context.Background(), ec); err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if spy.calls != 1 {
		t.Errorf("host setup was called %d times, want 1", spy.calls)
	}
	if mb.lastOpts.SSHAuthSock != "/tmp/spy-agent.sock" || mb.lastOpts.ContainerSockPath != "/tmp/spy-container.sock" || !mb.lastOpts.MountContainerSock {
		t.Errorf("mount options should carry the host sockets: %+v", mb.lastOpts)
	}
}

func TestDockerStage_ResolveImage(t *testing.T) {
	spy := &hostSetupSpy{}
	mb := &mockMountBuilder{}
	syncer := &mockConfigSyncer{}
	s := &DockerStage{
		DockerClient: &mockDockerClient{available: true, imageExists: true},
		ConfigSyncer: syncer,
		MountBuilder: mb,
		hostSetup:    spy.setup,
	}
	ec := &pipeline.ExecutionContext{Profile: hostFeatureProfile(), HomeDir: t.TempDir(), WorkDir: t.TempDir()}

	if err := s.ResolveImage(context.Background(), ec); err != nil {
		t.Fatalf("ResolveImage() error: %v", err)
	}
	if ec.DockerImage != "test-image:latest" {
		t.Errorf("DockerImage = %q, want test-image:latest", ec.DockerImage)
	}
	if ec.ContainerEnv.User == "" || !ec.ContainerEnv.SockRelay {
		t.Errorf("ContainerEnv should be set from the profile, got %+v", ec.ContainerEnv)
	}
	if spy.calls != 0 || syncer.syncCalled || syncer.onboardCalled || mb.lastOpts.HomeDir != "" {
		t.Errorf("ResolveImage must not stage, mount or set up the host: setup=%d sync=%v onboard=%v mounts=%+v",
			spy.calls, syncer.syncCalled, syncer.onboardCalled, mb.lastOpts)
	}
	if ec.DockerMounts != nil || ec.SSHAgentCleanup != nil || ec.ZellijCleanup != nil {
		t.Errorf("ResolveImage left launch state behind: mounts=%v", ec.DockerMounts)
	}
}

// The auth RunConfig built after a SkipHostFeatures run has no host sockets,
// relay or detected token, keeps the tool config mount, and carries the
// SELinux label only when the workspace is the home directory.
func TestAuthRunConfig_AfterSkipHostFeatures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		homeWork bool
		wantSPCT bool
	}{
		{"home directory workspace", true, true},
		{"regular workspace", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			work := t.TempDir()
			if tc.homeWork {
				work = home
			}
			s := &DockerStage{
				DockerClient:     &mockDockerClient{available: true, imageExists: true},
				ConfigSyncer:     &mockConfigSyncer{},
				MountBuilder:     mount.NewBuilder(),
				SkipHostFeatures: true,
				hostSetup:        (&hostSetupSpy{}).setup,
			}
			ec := &pipeline.ExecutionContext{Profile: hostFeatureProfile(), HomeDir: home, WorkDir: work}
			if err := s.Run(context.Background(), ec); err != nil {
				t.Fatalf("Run() error: %v", err)
			}

			rc := pipeline.AuthRunConfig(ec, "podman", "claude", []string{"claude", "auth", "status"})
			if got := slices.Contains(rc.SecurityOpts, "label=type:spc_t"); got != tc.wantSPCT {
				t.Errorf("spc_t in SecurityOpts = %v, want %v (%v)", got, tc.wantSPCT, rc.SecurityOpts)
			}
			toolMount := false
			for _, m := range rc.Mounts {
				if m.Target == mount.SSHAgentContainerPath || m.Target == mount.ContainerSockContainerPath {
					t.Errorf("host socket mounted: %+v", m)
				}
				if m.Target == ec.ContainerEnv.ToolDir("claude") {
					toolMount = true
				}
			}
			if !toolMount {
				t.Errorf("tool config mount missing: %+v", rc.Mounts)
			}
			for _, k := range []string{"GITHUB_TOKEN", "AW_ZELLIJ_RELAY_PORT", "AW_ZELLIJ_RELAY_HOST", "SSH_AUTH_SOCK"} {
				if _, ok := rc.EnvVars[k]; ok {
					t.Errorf("auth env should not carry %s", k)
				}
			}
		})
	}
}
