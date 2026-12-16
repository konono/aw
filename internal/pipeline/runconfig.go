package pipeline

import (
	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/docker"
	"github.com/konono/aw/v4/internal/platform"
	"github.com/konono/aw/v4/internal/toolinfo"
)

// BuildRunConfig constructs a docker.RunConfig from pipeline state.
func BuildRunConfig(ec *ExecutionContext, runtime string, command []string, envVars map[string]string) docker.RunConfig {
	return docker.RunConfig{
		ImageName:    ec.DockerImage,
		Mounts:       ec.DockerMounts,
		EnvVars:      envVars,
		WorkDir:      platform.ToContainerPath(ec.WorkDir),
		Command:      command,
		SecurityOpts: ec.DockerSecurityOpts,
		CapAdd:       ec.DockerCapAdd,
		GroupAdd:     docker.RootGroupAdd(),
		User:         docker.HostUserID(),
		Userns:       docker.PodmanUserns(runtime),
		Labels:       map[string]string{docker.ProfileLabel: ec.ProfileName},
	}
}

// authContainerEnv returns ec.ContainerEnv when DockerStage has run, otherwise Default().
func authContainerEnv(ec *ExecutionContext) containerenv.Config {
	if ec.ContainerEnv.User != "" {
		return ec.ContainerEnv
	}
	return containerenv.Default()
}

// baseEnvVars builds tool-specific env vars and adds core aw env vars (AW_USER, AW_HOME).
func baseEnvVars(userEnvVars map[string]string, tool string, cenv containerenv.Config) map[string]string {
	envVars := toolinfo.ContainerEnvVarsFor(userEnvVars, tool, cenv)
	envVars["AW_USER"] = cenv.User
	envVars["AW_HOME"] = cenv.Home
	return envVars
}

// AuthRunConfig constructs a minimal RunConfig for one-shot auth commands.
// Unlike ShellRunConfig/ToolRunConfig, auth omits SSH agent, gh token, skip
// flags and capabilities; aw auth runs DockerStage with SkipHostFeatures, so
// ec.DockerMounts carries no agent or container socket either. The security
// options are kept: DockerStage adds the SELinux label a home-directory
// workspace needs.
func AuthRunConfig(ec *ExecutionContext, runtime string, tool string, command []string) docker.RunConfig {
	cenv := authContainerEnv(ec)
	envVars := baseEnvVars(ec.EnvVars, tool, cenv)
	envVars["HOST_WORKSPACE"] = platform.ToContainerPath(ec.WorkDir)
	return docker.RunConfig{
		ImageName:    ec.DockerImage,
		Mounts:       ec.DockerMounts,
		EnvVars:      envVars,
		WorkDir:      platform.ToContainerPath(ec.WorkDir),
		Command:      command,
		SecurityOpts: ec.DockerSecurityOpts,
		GroupAdd:     docker.RootGroupAdd(),
		User:         docker.HostUserID(),
		Userns:       docker.PodmanUserns(runtime),
	}
}

// ShellEnvTool returns the tool name used when building container env for shell launch.
// Shell profiles have no EffectiveTool; claude paths are used for staging compatibility.
func ShellEnvTool(ec *ExecutionContext) string {
	tool := ec.Profile.EffectiveTool()
	if tool == "" {
		return "claude"
	}
	return tool
}

// ShellRunConfig constructs a RunConfig for an interactive shell in the container.
func ShellRunConfig(ec *ExecutionContext, runtime string, command []string) docker.RunConfig {
	envVars := ContainerEnvVars(ec, ShellEnvTool(ec))
	envVars["HOST_WORKSPACE"] = platform.ToContainerPath(ec.WorkDir)
	return BuildRunConfig(ec, runtime, command, envVars)
}

// ToolRunConfig constructs a RunConfig for launching an AI tool in the container.
func ToolRunConfig(ec *ExecutionContext, runtime, tool string, command []string) docker.RunConfig {
	envVars := ContainerEnvVars(ec, tool)
	envVars["HOST_WORKSPACE"] = platform.ToContainerPath(ec.WorkDir)
	return BuildRunConfig(ec, runtime, command, envVars)
}
