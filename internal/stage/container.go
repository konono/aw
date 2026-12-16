package stage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/distribution/reference"

	"github.com/konono/aw/v4/internal/config"
	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/docker"
	"github.com/konono/aw/v4/internal/image"
	"github.com/konono/aw/v4/internal/mount"
	"github.com/konono/aw/v4/internal/pathutil"
	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/sshagent"
	"github.com/konono/aw/v4/internal/toolinfo"
	"github.com/konono/aw/v4/internal/version"
	"github.com/konono/aw/v4/internal/zellij"
)

const (
	defaultImageName        = "aw-container"
	initScriptContainerPath = "/aw-init.sh"
)

// DockerStage builds the Docker image, creates volumes, syncs config, and builds mounts.
type DockerStage struct {
	DockerClient docker.Client
	ConfigSyncer config.Syncer
	MountBuilder mount.Builder

	// WarnStaleImage enables the warning for a profile whose image: pins an
	// official image older than aw. Only the launch pipeline sets it: aw build
	// and aw auth reuse this stage, and warning there would point at the
	// wrong fix or at a profile the user is not launching.
	WarnStaleImage bool

	// SkipHostFeatures leaves out the host-side setup for the container: the
	// SSH agent tunnel, the zellij relay, container socket detection and gh
	// token detection. aw auth sets it; its one-shot container uses none of
	// them, and the processes started would never be cleaned up.
	SkipHostFeatures bool

	// hostSetup stands in for setupContainerFeatures in tests.
	hostSetup func(ec *pipeline.ExecutionContext) (sshAuthSock, containerSockPath string)
}

// NewDockerStage creates a DockerStage with default implementations.
func NewDockerStage() *DockerStage {
	return &DockerStage{
		ConfigSyncer: config.NewSyncer(),
		MountBuilder: mount.NewBuilder(),
	}
}

func (s *DockerStage) Name() string { return "container" }

func (s *DockerStage) Run(ctx context.Context, ec *pipeline.ExecutionContext) error {
	if err := s.ResolveImage(ctx, ec); err != nil {
		return err
	}
	cenv := ec.ContainerEnv

	tool := ec.Profile.EffectiveTool()
	toolStageDir, toolContainerDir, err := s.syncToolConfig(ec, tool, cenv)
	if err != nil {
		return err
	}

	extraMounts := s.buildExtraMounts(ec)
	// Placed ahead of the user's mounts so a mount of their own on the same
	// path still wins.
	projectsMounts, err := claudeProjectsMounts(ec, tool, toolStageDir, toolContainerDir)
	if err != nil {
		return fmt.Errorf("share_claude_projects: %w", err)
	}
	extraMounts = append(projectsMounts, extraMounts...)
	var sshAuthSock, containerSockPath string
	if !s.SkipHostFeatures {
		setup := s.hostSetup
		if setup == nil {
			setup = s.setupContainerFeatures
		}
		sshAuthSock, containerSockPath = setup(ec)
	}

	if err := appendContainerContext(toolStageDir, ec); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: appending container context: %v\n", err)
	}

	sshAgentFwd := ec.Profile.EffectiveSSHAgentForwarding()
	mounts, err := s.MountBuilder.BuildMounts(mount.MountOptions{
		HomeDir:            ec.HomeDir,
		WorkDir:            ec.WorkDir,
		ContainerHome:      cenv.Home,
		ToolStageDir:       toolStageDir,
		ToolContainerDir:   toolContainerDir,
		MountGH:            ec.Profile.EffectiveMountGH(),
		MountSSH:           ec.Profile.EffectiveMountSSH(),
		SSHAgentForwarding: sshAgentFwd && !s.SkipHostFeatures,
		SSHAuthSock:        sshAuthSock,
		MountContainerSock: ec.Profile.EffectiveMountContainerSock() && !s.SkipHostFeatures,
		ContainerSockPath:  containerSockPath,
		ExtraMounts:        extraMounts,
	})
	if err != nil {
		return fmt.Errorf("building mounts: %w", err)
	}

	// spc_t grants connectto permissions for socket mounts (SSH agent,
	// container runtime) where container_t lacks connectto to
	// unconfined_t, and file access when :z can't be applied (home
	// directory). label=disable is NOT used because it breaks overlay
	// flock on RHEL10.
	if ec.SSHAgentReady || ec.ContainerSockReady || filepath.Clean(ec.WorkDir) == filepath.Clean(ec.HomeDir) {
		ec.DockerSecurityOpts = append(ec.DockerSecurityOpts, "label=type:spc_t")
	}

	ec.DockerMounts = mounts
	ec.DockerCapAdd = append(ec.DockerCapAdd, "AUDIT_WRITE")

	return nil
}

// ResolveImage makes the profile's image available and sets ec.DockerImage
// and ec.ContainerEnv; resolving may also clear an unusable pinned image from
// ec.Profile. It does no config staging, mount building or host setup, so aw
// build can use it before its own snapshot run. Run starts with it.
func (s *DockerStage) ResolveImage(ctx context.Context, ec *pipeline.ExecutionContext) error {
	if s.DockerClient == nil {
		s.DockerClient = docker.NewShellClient(ec.Profile.EffectiveContainerRuntime())
	}

	if err := s.DockerClient.CheckAvailable(); err != nil {
		return fmt.Errorf("container runtime is not available: %w", err)
	}

	cenv := containerenv.FromUser(ec.Profile.EffectiveContainerUser())
	if ec.Profile.Kubernetes != nil && ec.Profile.Kubernetes.SessionLog {
		cenv.SessionLog = true
	}
	if ec.Profile.EffectiveMountZellij() {
		cenv.SockRelay = true
	}
	ec.ContainerEnv = cenv

	imageName, err := s.resolveImage(ctx, ec, cenv)
	if err != nil {
		return err
	}
	ec.DockerImage = imageName
	return nil
}

func (s *DockerStage) resolveImage(ctx context.Context, ec *pipeline.ExecutionContext, cenv containerenv.Config) (string, error) {
	if ec.Profile.Image != "" {
		imageName, err := s.resolvePinnedImage(ctx, ec)
		if err != nil {
			return "", err
		}
		if imageName != "" {
			// Only the pinned image of the profile in ec is checked, so pins
			// in other profiles never produce this warning.
			if s.WarnStaleImage {
				fmt.Fprint(os.Stderr, staleOfficialImageWarning(ec.ProfileName, imageName, version.Version))
			}
			return imageName, nil
		}
		// The pinned image is unusable. Fall through to the official
		// image / template build so recoverable commands keep working.
		clearPinnedImage(ec)
	}

	if ec.Profile.Dockerfile == "" && !HasImageCustomizations(ec.Profile) {
		imageName, err := s.resolveOfficialImage(ctx, ec)
		if err != nil && ec.Profile.EffectiveImagePullPolicy() == profile.ImagePullPolicyAlways {
			return "", err
		}
		if err == nil && imageName != "" {
			return imageName, nil
		}
	}

	return s.buildImage(ctx, ec, cenv)
}

// resolvePinnedImage resolves the profile's explicit `image:` setting. It
// returns an empty name (without an error) when the image cannot be used, so
// the caller can fall back to the official image or a template build instead
// of aborting. Only image_pull_policy: always is treated as fatal, because
// there the user explicitly asked for that exact image to be pulled.
func (s *DockerStage) resolvePinnedImage(ctx context.Context, ec *pipeline.ExecutionContext) (string, error) {
	imageName := ec.Profile.Image
	policy := ec.Profile.EffectiveImagePullPolicy()
	runtime := ec.Profile.EffectiveContainerRuntime()

	fatal := func(err error) (string, error) {
		if policy == profile.ImagePullPolicyAlways {
			return "", err
		}
		fmt.Fprintf(os.Stderr, "Warning: %v\n", err)
		fmt.Fprintf(os.Stderr, "Warning: configured image '%s' is unavailable; falling back to the official image or a template build.\n", imageName)
		fmt.Fprintf(os.Stderr, "  To keep using it, load it via '%s load' or update the 'image:' field of profile '%s'.\n", runtime, ec.ProfileName)
		return "", nil
	}

	if policy != profile.ImagePullPolicyAlways {
		exists, err := s.DockerClient.ImageExists(ctx, imageName)
		if err != nil {
			return fatal(fmt.Errorf("checking image %q: %w", imageName, err))
		}
		if exists {
			fmt.Fprintf(os.Stderr, "Using pre-built image '%s'...\n", imageName)
			return imageName, nil
		}
		if policy == profile.ImagePullPolicyNever {
			return fatal(fmt.Errorf("image %q not found locally (image_pull_policy: never)", imageName))
		}
		if _, err := reference.ParseNormalizedNamed(imageName); err != nil {
			return fatal(fmt.Errorf("image %q not found locally and is not a valid image reference: %w", imageName, err))
		}
	}

	fmt.Fprintf(os.Stderr, "Pulling image '%s'...\n", imageName)
	if err := s.DockerClient.Pull(ctx, imageName); err != nil {
		return fatal(fmt.Errorf("pulling image %q: %w", imageName, err))
	}
	return imageName, nil
}

// clearPinnedImage drops the profile's `image:` setting so image resolution
// falls back to the official image or a template build.
//
// It also clears the entrypoint install toggles. A profile may opt out of the
// startup install with mise_install (or the deprecated skip_mise_install)
// because a snapshot image has the tools baked in. A fallback image has no
// such layer, so keeping the skip would start a container without them.
func clearPinnedImage(ec *pipeline.ExecutionContext) {
	ec.Profile.Image = ""
	if ec.Profile.EffectiveSkipMiseInstall() {
		fmt.Fprintln(os.Stderr, "  Re-enabling mise install: the fallback image does not have the snapshot's pre-installed tools.")
	}
	ec.Profile.SkipMiseInstall = nil
	ec.Profile.MiseInstall = nil
}

// HasImageCustomizations reports settings that must be present in the image
// before a container starts. OS packages are intentionally excluded: aw-init
// installs those at startup when using an existing image.
//
// mount_zellij is excluded too: the official image already ships zellij,
// panecom and aw-sockrelay, so requiring a local template build for it only
// rebuilt the same content on every launch.
func HasImageCustomizations(p profile.Profile) bool {
	if len(p.BuildEnv) > 0 || p.CACert != "" ||
		(p.ContainerUser != "" && p.ContainerUser != "agent") {
		return true
	}
	if p.Kubernetes != nil && p.Kubernetes.SessionLog {
		return true
	}
	return false
}

// HasBuildCustomizations includes packages because an explicit aw build bakes
// them into a template image, even though normal launches can install them at
// startup without building.
func HasBuildCustomizations(ec *pipeline.ExecutionContext) bool {
	return HasImageCustomizations(ec.Profile) ||
		len(pipeline.CollectPackages(ec.Profile.Packages, ec.OrigWorkDir)) > 0
}

const OfficialImageRegistry = "ghcr.io/konono"

// OfficialImageName returns the GHCR image reference for the given tool and OS.
func OfficialImageName(tool string, os profile.OSTemplate) string {
	return fmt.Sprintf("%s/aw-%s:%s-%s", OfficialImageRegistry, tool, version.Version, os)
}

func (s *DockerStage) resolveOfficialImage(ctx context.Context, ec *pipeline.ExecutionContext) (string, error) {
	policy := ec.Profile.EffectiveImagePullPolicy()
	if policy == profile.ImagePullPolicyBuild {
		return "", nil
	}

	tool := toolinfo.ImageTool(ec.Profile.EffectiveTool())

	imageName := OfficialImageName(tool, ec.Profile.EffectiveOS())

	switch policy {
	case profile.ImagePullPolicyAlways:
		fmt.Fprintf(os.Stderr, "Pulling official image '%s'...\n", imageName)
		if err := s.DockerClient.Pull(ctx, imageName); err != nil {
			return "", fmt.Errorf("pulling official image: %w", err)
		}
		return imageName, nil

	case profile.ImagePullPolicyNever:
		exists, err := s.DockerClient.ImageExists(ctx, imageName)
		if err != nil || !exists {
			return "", nil
		}
		fmt.Fprintf(os.Stderr, "Using official image '%s'...\n", imageName)
		return imageName, nil

	default: // auto
		exists, err := s.DockerClient.ImageExists(ctx, imageName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: checking official image: %v; falling back to build\n", err)
			return "", nil
		}
		if exists {
			fmt.Fprintf(os.Stderr, "Using official image '%s'...\n", imageName)
			return imageName, nil
		}
		fmt.Fprintf(os.Stderr, "Pulling official image '%s'...\n", imageName)
		if err := s.DockerClient.Pull(ctx, imageName); err != nil {
			fmt.Fprintf(os.Stderr, "Official image not available; building from template\n")
			return "", nil
		}
		return imageName, nil
	}
}

func (s *DockerStage) syncToolConfig(ec *pipeline.ExecutionContext, tool string, cenv containerenv.Config) (toolStageDir, toolContainerDir string, err error) {
	stageDir := filepath.Join(ec.HomeDir, ".agent-workspace")

	initScriptPath := filepath.Join(stageDir, "aw-init.sh")
	if err := os.MkdirAll(stageDir, 0755); err != nil {
		return "", "", fmt.Errorf("creating stage dir: %w", err)
	}
	if err := os.WriteFile(initScriptPath, image.InitScript(), 0755); err != nil {
		return "", "", fmt.Errorf("writing aw-init.sh: %w", err)
	}

	spec := toolSyncSpec(tool, ec.Profile)
	if spec != nil {
		srcDir := toolinfo.HomePath(tool, ec.HomeDir)
		toolStageDir = filepath.Join(stageDir, tool)
		toolContainerDir = toolinfo.ContainerDirFor(tool, cenv)
		if err := s.ConfigSyncer.SyncToolSettings(srcDir, toolStageDir, *spec); err != nil {
			return "", "", fmt.Errorf("syncing %s settings: %w", tool, err)
		}
	}

	if tool == "claude" && toolStageDir != "" {
		onboardingPath := filepath.Join(toolStageDir, ".claude.json")
		if err := s.ConfigSyncer.EnsureOnboardingState(onboardingPath); err != nil {
			return "", "", fmt.Errorf("ensuring onboarding state: %w", err)
		}
	}

	return toolStageDir, toolContainerDir, nil
}

func (s *DockerStage) buildExtraMounts(ec *pipeline.ExecutionContext) []docker.Mount {
	stageDir := filepath.Join(ec.HomeDir, ".agent-workspace")
	initScriptPath := filepath.Join(stageDir, "aw-init.sh")

	// aw owns this mount, so it labels it itself. buildMounts only adds :z to
	// the mounts it builds, and ExtraMounts are appended afterward so users
	// keep control of their own SELinux options -- which would otherwise leave
	// aw-init.sh with its home directory label and unreadable to container_t.
	extraMounts := []docker.Mount{
		{
			Source:   initScriptPath,
			Target:   initScriptContainerPath,
			ReadOnly: true,
			Options:  "z",
		},
	}
	for _, m := range ec.Profile.Mounts {
		source := pathutil.ExpandTilde(m.Source, ec.HomeDir)
		extraMounts = append(extraMounts, docker.Mount{
			Source:   source,
			Target:   m.Target,
			ReadOnly: m.IsReadOnly(),
			Options:  m.Options,
		})
	}
	return extraMounts
}

func (s *DockerStage) setupContainerFeatures(ec *pipeline.ExecutionContext) (sshAuthSock, containerSockPath string) {
	sshAgentFwd := ec.Profile.EffectiveSSHAgentForwarding()
	if sshAgentFwd && !ec.Profile.EffectiveMountSSH() {
		agent, err := sshagent.Setup(ec.Profile.EffectiveContainerRuntime(), ec.ContainerName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: ssh_agent_forwarding: %v\n", err)
		} else {
			sshAuthSock = agent.SocketPath
			ec.SSHAgentReady = true
			ec.SSHAgentCleanup = agent.Cleanup
			ec.SSHReaperInfo = agent
		}
	}

	if ec.Profile.EffectiveMountContainerSock() {
		sockPath, err := mount.DetectContainerSock(ec.Profile.EffectiveContainerRuntime())
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: mount_container_sock: %v\n", err)
		} else {
			containerSockPath = sockPath
			ec.ContainerSockReady = true
			fmt.Fprintf(os.Stderr, "Warning: mount_container_sock is enabled — the AI agent has full access to the container runtime\n")
		}
	}

	if ec.Profile.EffectiveGhToken() {
		token, err := DetectGhToken()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: gh_token: %v\n", err)
		} else {
			ec.GhTokenValue = token
		}
	}

	if ec.Profile.EffectiveMountZellij() {
		fwd, err := zellij.Setup(ec.Profile.EffectiveContainerRuntime(), ec.ContainerName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: mount_zellij: %v\n", err)
		} else {
			ec.ZellijReady = true
			ec.ZellijCleanup = fwd.Cleanup
			ec.ZellijSessionName = fwd.SessionName
			ec.ZellijPaneID = fwd.PaneID
			ec.ZellijEnvVar = fwd.Zellij
			ec.ZellijRelayPort = fwd.RelayAddr
			fmt.Fprintf(os.Stderr, "Warning: mount_zellij is enabled — the container can control your host zellij session\n")
		}
	}

	return sshAuthSock, containerSockPath
}

func toolSyncSpec(tool string, p profile.Profile) *config.ToolSyncSpec {
	credStore, seedHost := p.CodexSyncOptions()
	return config.ToolSyncSpecFor(tool, credStore, seedHost)
}
