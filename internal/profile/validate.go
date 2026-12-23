package profile

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ValidPackageName matches safe apt/dnf package names.
// Exported so that pipeline.CollectPackages can reuse it.
var ValidPackageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.+_\-:]*$`)

var dns1123LabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
var k8sQuantityRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?([eE][0-9]+)?([kKMGTPE]i?)?$`)

const (
	maxReaperTimeout         = 3600
	maxReaperReportRetention = 100
)

// reservedProfileNames are aw subcommand names that cannot be used as profile names.
var reservedProfileNames = map[string]bool{
	"update": true, "profiles": true, "default-dockerfile": true, "default-init-script": true,
	"build": true, "init": true, "auth": true, "login": true,
	"doctor": true, "reaper": true, "manifest": true,
}

// Validate checks that a profile configuration is semantically valid.
func Validate(p Profile) error {
	validators := []func(Profile) error{
		validateBasicFields,
		validateContainerFlags,
		func(p Profile) error { return validateAuth(p.Auth) },
		func(p Profile) error { return validateBuild(p.Build, p.Environment) },
		func(p Profile) error { return validateReaper(p.Reaper, p.Environment) },
		func(p Profile) error { return validateKubernetes(p.Kubernetes) },
		validateEnvFile,
	}
	for _, v := range validators {
		if err := v(p); err != nil {
			return err
		}
	}
	return nil
}

func validateBasicFields(p Profile) error {
	switch p.Environment {
	case EnvironmentHost, EnvironmentContainer:
	case "":
		return fmt.Errorf("environment is required (\"host\" or \"container\")")
	default:
		return fmt.Errorf("unknown environment: %q (must be \"host\" or \"container\")", p.Environment)
	}

	switch p.Launch {
	case LaunchShell, LaunchClaude, LaunchCodex, LaunchOpenCode, LaunchCursor, LaunchAntigravity:
	case "":
		return fmt.Errorf("launch is required (\"shell\", \"claude\", \"codex\", \"opencode\", \"cursor\", or \"antigravity\")")
	default:
		return fmt.Errorf("unknown launch mode: %q (must be \"shell\", \"claude\", \"codex\", \"opencode\", \"cursor\", or \"antigravity\")", p.Launch)
	}

	switch p.OS {
	case "", OSDebian12, OSDebian13, OSUBI9, OSUBI10, OSUbuntu2604:
	default:
		return fmt.Errorf("unknown os: %q (must be \"debian12\", \"debian13\", \"ubi9\", \"ubi10\", or \"ubuntu2604\")", p.OS)
	}

	if p.OS != "" && p.Environment != EnvironmentContainer {
		return fmt.Errorf("os is only valid with environment: container")
	}
	if p.OS != "" && p.Dockerfile != "" {
		return fmt.Errorf("os and dockerfile are mutually exclusive; use os for built-in templates or dockerfile for a custom Dockerfile")
	}
	if p.Image != "" && p.Environment != EnvironmentContainer {
		return fmt.Errorf("image is only valid with environment: container")
	}
	if p.Dockerfile != "" && p.Environment != EnvironmentContainer {
		return fmt.Errorf("dockerfile is only valid with environment: container")
	}

	switch p.ImagePullPolicy {
	case "", ImagePullPolicyAuto, ImagePullPolicyAlways, ImagePullPolicyNever, ImagePullPolicyBuild:
	default:
		return fmt.Errorf("unknown image_pull_policy: %q (must be \"auto\", \"always\", \"never\", or \"build\")", p.ImagePullPolicy)
	}
	if p.ImagePullPolicy != "" && p.Environment != EnvironmentContainer {
		return fmt.Errorf("image_pull_policy is only valid with environment: container")
	}

	if p.PackageManager != "" && p.PackageManager != "apt" {
		return fmt.Errorf("package_manager %q is no longer supported: the devbox package manager was removed in v5. "+
			"Remove the package_manager key and move devbox packages to mise.toml, the profile's packages, or a custom dockerfile "+
			"(see docs/migration-v5.md)", p.PackageManager)
	}

	switch p.ContainerRuntime {
	case "", ContainerRuntimeDocker, ContainerRuntimePodman:
	default:
		return fmt.Errorf("unknown container_runtime: %q (must be \"docker\" or \"podman\")", p.ContainerRuntime)
	}

	return nil
}

func validateContainerFlags(p Profile) error {
	if p.MiseInstall != nil && p.SkipMiseInstall != nil {
		return fmt.Errorf("mise_install and skip_mise_install are mutually exclusive; use mise_install only")
	}
	if p.EffectiveSkipMiseInstall() && p.Environment != EnvironmentContainer {
		return fmt.Errorf("mise_install/skip_mise_install is only valid with environment: container")
	}
	if p.EffectiveAutoDepsInstall() && p.Environment != EnvironmentContainer {
		return fmt.Errorf("auto_deps_install is only valid with environment: container")
	}
	if p.ContainerUser != "" && p.Environment != EnvironmentContainer {
		return fmt.Errorf("container_user is only valid with environment: container")
	}
	if p.EffectiveSSHAgentForwarding() && p.Environment != EnvironmentContainer {
		return fmt.Errorf("ssh_agent_forwarding is only valid with environment: container")
	}
	if p.EffectiveGhToken() && p.Environment != EnvironmentContainer {
		return fmt.Errorf("gh_token is only valid with environment: container")
	}
	if p.EffectiveMountGH() && p.EffectiveGhToken() {
		return fmt.Errorf("mount_gh and gh_token are mutually exclusive; use gh_token instead")
	}
	if p.EffectiveMountContainerSock() && p.Environment != EnvironmentContainer {
		return fmt.Errorf("mount_container_sock is only valid with environment: container")
	}
	if p.EffectiveMountZellij() && p.Environment != EnvironmentContainer {
		return fmt.Errorf("mount_zellij is only valid with environment: container")
	}

	if len(p.Packages) > 0 && p.Environment != EnvironmentContainer {
		return fmt.Errorf("packages is only valid with environment: container")
	}
	for i, pkg := range p.Packages {
		if !ValidPackageName.MatchString(pkg) {
			return fmt.Errorf("packages[%d]: invalid package name %q (must match %s)", i, pkg, ValidPackageName.String())
		}
	}

	if len(p.Mounts) > 0 && p.Environment != EnvironmentContainer {
		return fmt.Errorf("mounts are only valid with environment: container")
	}
	for i, m := range p.Mounts {
		if m.Source == "" {
			return fmt.Errorf("mount[%d]: source is required", i)
		}
		if m.Target == "" {
			return fmt.Errorf("mount[%d]: target is required", i)
		}
		switch m.Mode {
		case "", MountModeRO, MountModeRW:
		default:
			return fmt.Errorf("mount[%d]: unknown mode %q (must be \"ro\" or \"rw\")", i, m.Mode)
		}
	}

	if len(p.BuildEnv) > 0 && p.Environment != EnvironmentContainer {
		return fmt.Errorf("build_env is only valid with environment: container")
	}
	for k := range p.BuildEnv {
		if strings.HasPrefix(k, "AW_") {
			return fmt.Errorf("build_env key %q conflicts with reserved AW_* prefix", k)
		}
	}

	if p.CACert != "" && p.Environment != EnvironmentContainer {
		return fmt.Errorf("ca_cert is only valid with environment: container")
	}

	return nil
}

func validateReaper(reaper *ReaperProfileConfig, env Environment) error {
	if reaper == nil {
		return nil
	}
	if env != EnvironmentContainer {
		return fmt.Errorf("reaper is only valid with environment: container")
	}
	if reaper.Timeout < 0 {
		return fmt.Errorf("reaper.timeout must be >= 0")
	}
	if reaper.Timeout > maxReaperTimeout {
		return fmt.Errorf("reaper.timeout must be <= %d", maxReaperTimeout)
	}
	if reaper.ReportRetention < 0 {
		return fmt.Errorf("reaper.report-retention must be >= 0")
	}
	if reaper.ReportRetention > maxReaperReportRetention {
		return fmt.Errorf("reaper.report-retention must be <= %d", maxReaperReportRetention)
	}
	switch reaper.CollectLogs {
	case "", "always", "on_failure", "never":
	default:
		return fmt.Errorf("reaper.collect-logs must be one of: always, on_failure, never")
	}
	return nil
}

func validateBuild(build *BuildConfig, env Environment) error {
	if build == nil {
		return nil
	}
	if env != EnvironmentContainer {
		return fmt.Errorf("build is only valid with environment: container")
	}
	for i, inc := range build.Include {
		if inc.Src == "" {
			return fmt.Errorf("build.include[%d]: src is required", i)
		}
		if inc.Dst == "" {
			return fmt.Errorf("build.include[%d]: dst is required", i)
		}
		if !strings.HasPrefix(inc.Dst, "/") {
			return fmt.Errorf("build.include[%d]: dst must be an absolute path", i)
		}
	}
	return nil
}

func validateAuth(auth *AuthConfig) error {
	if auth == nil {
		return nil
	}

	if auth.OnLaunch != nil {
		switch auth.OnLaunch.Check {
		case "", AuthOnLaunchCheckNone, AuthOnLaunchCheckWarn, AuthOnLaunchCheckRequire:
			// ok
		default:
			return fmt.Errorf("unknown auth.on_launch.check: %q (must be \"none\", \"warn\", or \"require\")", auth.OnLaunch.Check)
		}
	}

	if auth.Codex != nil {
		switch auth.Codex.LoginMode {
		case "", CodexLoginModeBrowser, CodexLoginModeDevice, CodexLoginModeAPIKey, CodexLoginModeAccessToken:
			// ok
		default:
			return fmt.Errorf("unknown auth.codex.login_mode: %q (must be \"browser\", \"device\", \"api-key\", or \"access-token\")", auth.Codex.LoginMode)
		}
		switch auth.Codex.CredentialsStore {
		case "", CodexCredentialsStoreFile, CodexCredentialsStoreKeyring, CodexCredentialsStoreAuto:
			// ok
		default:
			return fmt.Errorf("unknown auth.codex.credentials_store: %q (must be \"file\", \"keyring\", or \"auto\")", auth.Codex.CredentialsStore)
		}
		switch auth.Codex.SeedFromHost {
		case "", AuthSeedFromHostIfMissing, AuthSeedFromHostAlways, AuthSeedFromHostNever:
			// ok
		default:
			return fmt.Errorf("unknown auth.codex.seed_from_host: %q (must be \"if_missing\", \"always\", or \"never\")", auth.Codex.SeedFromHost)
		}
		switch auth.Codex.PersistAuth {
		case "", AuthPersistModeStage:
			// ok
		default:
			return fmt.Errorf("unknown auth.codex.persist_auth: %q (must be \"stage\")", auth.Codex.PersistAuth)
		}
	}

	if auth.Claude != nil {
		switch auth.Claude.LoginMode {
		case "", ClaudeLoginModeBrowser, ClaudeLoginModeConsole, ClaudeLoginModeEmail, ClaudeLoginModeSSO:
			// ok
		default:
			return fmt.Errorf("unknown auth.claude.login_mode: %q (must be \"browser\", \"console\", \"email\", or \"sso\")", auth.Claude.LoginMode)
		}
	}

	if auth.Antigravity != nil {
		switch auth.Antigravity.LoginMode {
		case "", AntigravityLoginModeNoBrowser, AntigravityLoginModeBrowser:
			// ok
		default:
			return fmt.Errorf("unknown auth.antigravity.login_mode: %q (must be \"no-browser\" or \"browser\")", auth.Antigravity.LoginMode)
		}
	}

	return nil
}

func validateKubernetes(k *KubernetesConfig) error {
	if k == nil {
		return nil
	}
	switch k.Mode {
	case "", KubernetesModeInteractive, KubernetesModeChat:
	default:
		return fmt.Errorf("unknown kubernetes.mode: %q (must be \"interactive\" or \"chat\")", k.Mode)
	}
	if k.Namespace != "" {
		if len(k.Namespace) > 63 {
			return fmt.Errorf("kubernetes.namespace must be 63 characters or less")
		}
		if !dns1123LabelRe.MatchString(k.Namespace) {
			return fmt.Errorf("kubernetes.namespace %q is not a valid DNS-1123 label (must be lowercase alphanumeric or '-', and start/end with alphanumeric)", k.Namespace)
		}
	}
	if k.WorkspaceSize != "" {
		if !k8sQuantityRe.MatchString(k.WorkspaceSize) {
			return fmt.Errorf("kubernetes.workspace_size must be a valid Kubernetes quantity (e.g. \"10Gi\", \"1073741824\", \"1.5Gi\")")
		}
	}
	if k.Secrets != nil {
		for i, f := range k.Secrets.Files {
			if f.Source == "" {
				return fmt.Errorf("kubernetes.secrets.files[%d]: source is required", i)
			}
			if f.MountPath == "" {
				return fmt.Errorf("kubernetes.secrets.files[%d]: mountPath is required", i)
			}
			if !strings.HasPrefix(f.MountPath, "/") {
				return fmt.Errorf("kubernetes.secrets.files[%d]: mountPath must be an absolute path", i)
			}
		}
	}
	return nil
}

// ValidateConfig checks the entire config for errors.
func ValidateConfig(cfg *Config) error {
	if len(cfg.Profiles) == 0 {
		return fmt.Errorf("no profiles defined")
	}

	// Check that default profile exists if specified
	if cfg.Default != "" {
		if _, ok := cfg.Profiles[cfg.Default]; !ok {
			return fmt.Errorf("default profile %q not found in profiles", cfg.Default)
		}
	}

	// Validate each profile
	var errs []string
	for name, p := range cfg.Profiles {
		if reservedProfileNames[name] {
			errs = append(errs, fmt.Sprintf("profile %q: name conflicts with aw subcommand", name))
		}
		if err := Validate(p); err != nil {
			errs = append(errs, fmt.Sprintf("profile %q: %v", name, err))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("config validation errors:\n  %s", strings.Join(errs, "\n  "))
	}

	return nil
}

func validateEnvFile(p Profile) error {
	if len(p.EnvFile) > 0 && p.Environment != EnvironmentContainer {
		return fmt.Errorf("env_file is only valid with environment: container")
	}
	for i, f := range p.EnvFile {
		if f == "" {
			return fmt.Errorf("env_file[%d] must not be empty", i)
		}
	}
	return nil
}

// ValidateNamed validates p as the profile called name, which adds the check
// that the name does not shadow an aw subcommand.
func ValidateNamed(name string, p Profile) error {
	if reservedProfileNames[name] {
		return fmt.Errorf("name conflicts with aw subcommand")
	}
	return Validate(p)
}

// ValidateDeclared validates the profile called name as the config files
// declare it, including settings Load withheld pending trust. Validation only
// reads them; nothing is applied and nothing is asked. It suits reporting on
// profiles that are not being launched; the launched profile is validated
// after ConfirmProjectTrust instead, since declining can make it valid.
func ValidateDeclared(cfg *Config, name string) error {
	p, ok := cfg.Profiles[name]
	if !ok {
		return fmt.Errorf("profile %q not found", name)
	}
	if cfg.pendingTrust != nil {
		if full, ok := cfg.pendingTrust.full[name]; ok {
			p = full
		}
	}
	return ValidateNamed(name, p)
}

// ProfileProblems returns one line per profile other than skip that
// ValidateConfig would reject, sorted by profile name. aw run uses it to warn
// about broken profiles without refusing to launch a valid one.
// Profiles are checked as declared (see ValidateDeclared).
func ProfileProblems(cfg *Config, skip string) []string {
	names := make([]string, 0, len(cfg.Profiles))
	for name := range cfg.Profiles {
		if name != skip {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	var problems []string
	for _, name := range names {
		if err := ValidateDeclared(cfg, name); err != nil {
			problems = append(problems, fmt.Sprintf("profile %q: %v", name, err))
		}
	}
	return problems
}
