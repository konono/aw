package docker

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konono/aw/v4/internal/platform"

	"golang.org/x/term"
)

// Mount represents a Docker mount (bind mount or named volume).
type Mount struct {
	Source   string
	Target   string
	ReadOnly bool
	IsVolume bool   // true = named volume, false = bind mount
	Options  string // extra mount options (e.g. "z", "Z,nocopy")
}

// ProfileLabel is the container label recording which aw profile started a
// container. The name alone cannot be parsed back into a profile: both the
// profile and the workspace segment of the name may contain hyphens, so there
// is no unambiguous split.
const ProfileLabel = "aw.profile"

// RunConfig holds the configuration for running a Docker container.
type RunConfig struct {
	ImageName    string
	Mounts       []Mount
	EnvVars      map[string]string
	WorkDir      string
	Command      []string
	Entrypoint   string   // overrides the image's ENTRYPOINT when non-empty
	SecurityOpts []string // --security-opt values (e.g. "label=disable")
	CapAdd       []string // --cap-add values (e.g. "AUDIT_WRITE")
	GroupAdd     []string // --group-add values (e.g. "0" for root group)
	User         string   // overrides the image's USER (e.g. "1000:1000")
	Userns       string   // --userns value (e.g. "keep-id" for rootless Podman)
	Labels       map[string]string // --label values recording aw metadata
}

// Client is the interface for Docker operations.
type Client interface {
	CheckAvailable() error
	Build(ctx context.Context, imageName, contextDir, dockerfilePath string, buildArgs map[string]string, noCache bool) error
	ImageExists(ctx context.Context, imageName string) (bool, error)
	ImageUser(ctx context.Context, imageName string) (string, error)
	Pull(ctx context.Context, imageName string) error
	Save(ctx context.Context, imageName, outputPath string) error
	Tag(ctx context.Context, source, target string) error
	Push(ctx context.Context, imageName string) error
	RunOneShot(ctx context.Context, config RunConfig) (containerID string, err error)
	Commit(ctx context.Context, containerID, imageName string, changes []string) error
	InspectCommitEnv(ctx context.Context, containerID string) (CommitEnv, error)
	RemoveContainer(ctx context.Context, containerID string) error
}

// ShellClient implements Client by shelling out to the docker CLI.
type ShellClient struct {
	// DockerPath is the path to the docker binary. Defaults to "docker".
	DockerPath string
}

// NewShellClient creates a new ShellClient for the given container runtime.
// If runtime is empty, it defaults to "docker".
func NewShellClient(runtime string) *ShellClient {
	if runtime == "" {
		runtime = "docker"
	}
	return &ShellClient{DockerPath: runtime}
}

func (c *ShellClient) dockerCmd() string {
	if c.DockerPath != "" {
		return c.DockerPath
	}
	return "docker"
}

// DockerCmd returns the container runtime command name (e.g. "docker" or "podman").
func (c *ShellClient) DockerCmd() string {
	return c.dockerCmd()
}

// CheckAvailable verifies that the container runtime is installed and running.
func (c *ShellClient) CheckAvailable() error {
	if _, err := exec.LookPath(c.dockerCmd()); err != nil {
		return fmt.Errorf("%s is not installed or not in PATH", c.dockerCmd())
	}

	cmd := exec.Command(c.dockerCmd(), "info")
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s daemon is not running", c.dockerCmd())
	}
	return nil
}

// Build builds a Docker image from the given build context directory.
// If dockerfilePath is non-empty, it is passed via -f to specify the Dockerfile.
// buildArgs are passed as --build-arg KEY=VALUE.
func (c *ShellClient) Build(ctx context.Context, imageName, contextDir, dockerfilePath string, buildArgs map[string]string, noCache bool) error {
	args := []string{"build", "--load", "-t", imageName}
	if noCache {
		args = append(args, "--no-cache")
	}
	if dockerfilePath != "" {
		args = append(args, "-f", dockerfilePath)
	}
	for _, k := range slices.Sorted(maps.Keys(buildArgs)) {
		args = append(args, "--build-arg", fmt.Sprintf("%s=%s", k, buildArgs[k]))
	}
	args = append(args, contextDir)
	cmd := exec.CommandContext(ctx, c.dockerCmd(), args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// ImageExists checks whether an image exists locally.
func (c *ShellClient) ImageExists(ctx context.Context, imageName string) (bool, error) {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "image", "inspect", imageName)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if isImageInspectNotFound(output) {
			return false, nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			msg := strings.TrimSpace(string(output))
			if msg == "" {
				msg = exitErr.Error()
			}
			return false, fmt.Errorf("%s image inspect %q failed: %s", c.dockerCmd(), imageName, msg)
		}
		return false, err
	}
	return true, nil
}

// ImageUser returns the USER configured in a local image. An image without
// USER returns an empty string.
func (c *ShellClient) ImageUser(ctx context.Context, imageName string) (string, error) {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "image", "inspect", "--format", "{{.Config.User}}", imageName)
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s image inspect %q: %w", c.dockerCmd(), imageName, err)
	}
	return strings.TrimSpace(string(output)), nil
}

func isImageInspectNotFound(output []byte) bool {
	msg := strings.ToLower(strings.TrimSpace(string(output)))
	for _, marker := range []string{
		"no such image",
		"no such object",
		"image not known",
		"image unknown",
		"unable to find image",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// Pull downloads a container image from a registry.
func (c *ShellClient) Pull(ctx context.Context, imageName string) error {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "pull", imageName)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s pull %q: %w", c.dockerCmd(), imageName, err)
	}
	return nil
}

// Save exports a container image to a tar archive.
func (c *ShellClient) Save(ctx context.Context, imageName, outputPath string) error {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "save", "-o", outputPath, imageName)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

type runMode struct {
	interactive bool
	autoRemove  bool
	initProcess bool
	name        string
}

// attachedMode is a throwaway container attached to the terminal (aw auth).
var attachedMode = runMode{interactive: true, autoRemove: true, initProcess: true}

// execMode is a named session container that the reaper removes.
func execMode(containerName string) runMode {
	return runMode{interactive: true, initProcess: true, name: containerName}
}

// BuildCreateArgs constructs the `create` arguments for an attached,
// auto-removed container (aw auth). The environment is not part of the
// arguments: it is passed through an env-file. Exported for testing.
func BuildCreateArgs(config RunConfig) []string {
	return buildCreateArgs(config, attachedMode, "")
}

// BuildOneShotCreateArgs constructs `create` arguments for a non-interactive,
// non-auto-remove container. The container is given a unique name so it can
// be committed and removed later.
func BuildOneShotCreateArgs(containerName string, config RunConfig) []string {
	return buildCreateArgs(config, runMode{name: containerName}, "")
}

// BuildExecCreateArgs constructs `create` arguments for a session container:
// interactive, with --init and a name, without --rm (the reaper removes it).
func BuildExecCreateArgs(containerName string, config RunConfig) []string {
	return buildCreateArgs(config, execMode(containerName), "")
}

// buildCreateArgs builds `create` arguments. Environment values never go on
// the command line: envFile, when set, names the env-file holding them.
func buildCreateArgs(config RunConfig, mode runMode, envFile string) []string {
	args := []string{"create"}
	if mode.interactive {
		args = append(args, "-it")
	}
	if mode.autoRemove {
		args = append(args, "--rm")
	}
	if mode.initProcess {
		args = append(args, "--init")
	}
	if mode.name != "" {
		args = append(args, "--name", mode.name)
	}
	args = append(args, "--pids-limit", "8192")

	// Sorted so the command line is stable and testable.
	for _, k := range slices.Sorted(maps.Keys(config.Labels)) {
		args = append(args, "--label", k+"="+config.Labels[k])
	}

	if config.Userns != "" {
		args = append(args, "--userns", config.Userns)
	}

	for _, opt := range config.SecurityOpts {
		args = append(args, "--security-opt", opt)
	}

	for _, cap := range config.CapAdd {
		args = append(args, "--cap-add", cap)
	}

	for _, group := range config.GroupAdd {
		args = append(args, "--group-add", group)
	}

	if envFile != "" {
		args = append(args, "--env-file", envFile)
	}

	for _, m := range config.Mounts {
		mountArg := fmt.Sprintf("%s:%s", m.Source, m.Target)
		if suffix := mountSuffix(m); suffix != "" {
			mountArg += ":" + suffix
		}
		args = append(args, "-v", mountArg)
	}

	if config.User != "" {
		args = append(args, "--user", config.User)
	}

	if config.WorkDir != "" {
		args = append(args, "--workdir", config.WorkDir)
	}

	if config.Entrypoint != "" {
		args = append(args, "--entrypoint", config.Entrypoint)
	}

	args = append(args, config.ImageName)
	args = append(args, config.Command...)

	return args
}

// mountSuffix builds the colon-separated suffix for a -v mount argument
// by combining the access mode (ro/rw) with any extra options (z, Z, nocopy, etc.).
func mountSuffix(m Mount) string {
	var parts []string
	if m.ReadOnly {
		parts = append(parts, "ro")
	}
	if m.Options != "" {
		parts = append(parts, m.Options)
	}
	return strings.Join(parts, ",")
}

// ExecRunForeground runs a container in the foreground (no detach+attach).
// Use for one-shot commands passed via -- where the container exits quickly.
// Unlike ExecRun, signals are not absorbed — SIGTERM/SIGHUP terminate the
// process naturally, and the reaper handles container cleanup.
func (c *ShellClient) ExecRunForeground(containerName string, config RunConfig, spawnReaper func() (*os.File, func(), error)) error {
	writeFd, abort, err := spawnReaper()
	if err != nil {
		return fmt.Errorf("reaper: %w", err)
	}

	id, err := c.createContainer(context.Background(), config, execMode(containerName), os.Stderr)
	if err != nil {
		if abort != nil {
			abort()
		}
		return fmt.Errorf("creating container: %w", err)
	}

	cmd := c.startCommand(context.Background(), id, true, true)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	runErr := cmd.Run()

	// A non-zero exit, including a start that failed, leaves the container
	// to the reaper, which removes it once it is no longer running.
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			c.forceRemove(id)
			if abort != nil {
				abort()
			}
			return fmt.Errorf("starting container: %w", runErr)
		}
	}

	_ = writeFd.Close()
	os.Exit(exitCode)
	return nil
}

// ExecRun starts a container in detached mode, then attaches to it.
// SIGTERM and SIGHUP are absorbed so the container survives external signals.
// If the attach session is interrupted, it auto-reconnects while the container
// is still running. This function does not return on success (calls os.Exit).
// Post-container tasks must be registered in ReaperSpec.Tasks.
func (c *ShellClient) ExecRun(containerName string, config RunConfig, spawnReaper func() (*os.File, func(), error)) error {
	// Spawn reaper before starting the container so there is no window
	// where a SIGKILL could leave an orphaned container with no reaper/spec.
	writeFd, abort, err := spawnReaper()
	if err != nil {
		return fmt.Errorf("reaper: %w", err)
	}

	id, err := c.createContainer(context.Background(), config, execMode(containerName), os.Stderr)
	if err != nil {
		if abort != nil {
			abort()
		}
		return fmt.Errorf("creating container: %w", err)
	}
	startCmd := c.startCommand(context.Background(), id, false, false)
	startCmd.Stderr = os.Stderr
	if err := startCmd.Run(); err != nil {
		// The reaper is aborted without cleanup, so remove the container here.
		c.forceRemove(id)
		if abort != nil {
			abort()
		}
		return fmt.Errorf("starting container: %w", err)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, platform.ContainerSurvivalSignals()...)
	go func() {
		for range sigCh {
		}
	}()

	const (
		maxRapidFailures  = 3
		maxAttachAttempts = 20
	)
	rapidFailures := 0
	attachAttempts := 0

	for {
		start := time.Now()

		attachCmd := exec.Command(c.dockerCmd(), "attach", "--sig-proxy=false", containerName)
		attachCmd.Stdin = os.Stdin
		attachCmd.Stdout = os.Stdout
		attachCmd.Stderr = os.Stderr
		_ = attachCmd.Run()

		if !c.isContainerRunning(containerName) {
			break
		}

		// Non-TTY stdin (pipes, redirects, CI) cannot reconnect attach,
		// so exit the loop and let the reaper handle the container.
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			break
		}

		attachAttempts++
		if attachAttempts >= maxAttachAttempts {
			break
		}

		if time.Since(start) < time.Second {
			rapidFailures++
			if rapidFailures >= maxRapidFailures {
				break
			}
		} else {
			rapidFailures = 0
		}
	}

	signal.Stop(sigCh)
	close(sigCh)

	// Get exit code before closing the pipe — once the reaper fires it may
	// remove the container before we can inspect it.
	// Only query when the container has actually stopped; a running container's
	// State.ExitCode is 0 (default) which would mask the abnormal exit.
	exitCode := 1
	if !c.isContainerRunning(containerName) {
		exitCode = c.getContainerExitCode(containerName)
	}

	// Close pipe to signal the reaper. If the container already exited, the
	// reaper proceeds to cleanup immediately. If still running (TTY lost),
	// the reaper's podman-wait blocks until the container eventually stops,
	// then runs cleanup (SSH tunnel, container rm, report).
	_ = writeFd.Close()
	os.Exit(exitCode)
	return nil
}

func (c *ShellClient) inspectField(name, tmpl string) (string, error) {
	out, err := exec.Command(c.dockerCmd(), "inspect", "--format", tmpl, name).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// isContainerRunning returns true if the container is confirmed running,
// false if confirmed stopped or not found. Retries on transient inspect
// failures to avoid misidentifying a running container as stopped.
func (c *ShellClient) isContainerRunning(name string) bool {
	const maxRetries = 3
	for i := range maxRetries {
		out, err := exec.Command(c.dockerCmd(), "inspect", "--format", "{{.State.Running}}", name).CombinedOutput()
		if err == nil {
			return strings.TrimSpace(string(out)) == "true"
		}
		if IsInspectNotRecoverable(out, err) {
			return false
		}
		if i < maxRetries-1 {
			time.Sleep(500 * time.Millisecond)
		}
	}
	// All retries failed — assume still running so the attach loop
	// continues rather than exiting with a wrong exit code.
	return true
}

// IsInspectNotRecoverable returns true when an inspect error is permanent
// (container not found or runtime binary missing) rather than transient.
func IsInspectNotRecoverable(output []byte, err error) bool {
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(string(output)))
	return strings.Contains(msg, "no such container") ||
		strings.Contains(msg, "no such object")
}

func (c *ShellClient) getContainerExitCode(name string) int {
	const maxRetries = 3
	for i := range maxRetries {
		val, err := c.inspectField(name, "{{.State.ExitCode}}")
		if err == nil {
			if code, perr := strconv.Atoi(val); perr == nil {
				return code
			}
		}
		if i < maxRetries-1 {
			time.Sleep(500 * time.Millisecond)
		}
	}
	return 1
}

// RunOneShot runs a container non-interactively and returns the container name.
// The container is NOT automatically removed so it can be committed.
func (c *ShellClient) RunOneShot(ctx context.Context, config RunConfig) (string, error) {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	containerName := fmt.Sprintf("aw-snapshot-%x", b)

	// The caller removes the container by name, whether or not this fails.
	id, err := c.createContainer(ctx, config, runMode{name: containerName}, os.Stderr)
	if err != nil {
		return containerName, err
	}
	cmd := c.startCommand(ctx, id, true, false)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return containerName, err
	}
	return containerName, nil
}

// Commit creates an image from a container's changes.
// changes are Dockerfile instructions (e.g. "ENV FOO=bar").
func (c *ShellClient) Commit(ctx context.Context, containerID, imageName string, changes []string) error {
	args := []string{"commit"}
	for _, ch := range changes {
		args = append(args, "--change", ch)
	}
	args = append(args, containerID, imageName)
	cmd := exec.CommandContext(ctx, c.dockerCmd(), args...)
	cmd.Stdout = nil
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// RemoveContainer removes a stopped container.
func (c *ShellClient) RemoveContainer(ctx context.Context, containerID string) error {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "rm", containerID)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}

// Tag tags a local image with a new name.
func (c *ShellClient) Tag(ctx context.Context, source, target string) error {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "tag", source, target)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// Push pushes an image to a container registry.
func (c *ShellClient) Push(ctx context.Context, imageName string) error {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "push", imageName)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// ErrEnvNotFound reports that a container was inspected successfully but does
// not define the requested environment variable. Callers must distinguish this
// from an inspect that failed outright, where nothing is known about the
// container.
var ErrEnvNotFound = errors.New("environment variable not set")

// ContainerInfo holds metadata about a container for listing/selection.
type ContainerInfo struct {
	Name    string
	Status  string
	Image   string
	Profile string // aw profile that started it, from the ProfileLabel label
}

// awListFormat asks for the profile label by name. {{.Labels}} renders as
// "k=v,k=v" on docker but as Go's "map[k:v k:v]" on podman 5.x, so reading the
// whole set means parsing two formats; {{.Label "k"}} prints just the value on
// both.
const awListFormat = "{{.Names}}\t{{.Status}}\t{{.Image}}\t{{.Label \"" + ProfileLabel + "\"}}"

// ListAwContainers lists all running and exited containers matching the aw naming pattern.
func (c *ShellClient) ListAwContainers(ctx context.Context) ([]ContainerInfo, error) {
	cmd := exec.CommandContext(ctx, c.dockerCmd(), "ps", "-a",
		"--filter", "name=^aw-.*-[0-9a-f]+$",
		"--format", awListFormat)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s ps: %w", c.dockerCmd(), err)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil, nil
	}
	var result []ContainerInfo
	for _, line := range strings.Split(text, "\n") {
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) < 3 {
			continue
		}
		info := ContainerInfo{
			Name:   parts[0],
			Status: parts[1],
			Image:  parts[2],
		}
		if len(parts) == 4 {
			info.Profile = strings.TrimSpace(parts[3])
		}
		result = append(result, info)
	}
	return result, nil
}

// InspectContainerEnv returns the value of a named environment variable from a container's config.
func (c *ShellClient) InspectContainerEnv(ctx context.Context, containerName, envKey string) (string, error) {
	out, err := exec.CommandContext(ctx, c.dockerCmd(), "inspect",
		"--format", `{{range .Config.Env}}{{println .}}{{end}}`, containerName).Output()
	if err != nil {
		return "", fmt.Errorf("inspecting container %q: %w", containerName, err)
	}
	prefix := envKey + "="
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix), nil
		}
	}
	return "", fmt.Errorf("%w: %q in container %q", ErrEnvNotFound, envKey, containerName)
}

// StartDetached starts a container in detached mode without attaching.
func (c *ShellClient) StartDetached(containerName string, config RunConfig) error {
	id, err := c.createContainer(context.Background(), config, execMode(containerName), os.Stderr)
	if err != nil {
		return err
	}
	cmd := c.startCommand(context.Background(), id, false, false)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		c.forceRemove(id)
		return err
	}
	return nil
}

// RunAttached runs config in a new auto-removed container attached to the
// terminal (stdin included), like `run -it --rm --init`. The container is
// removed if it never starts or ctx is cancelled, which --rm does not cover.
func (c *ShellClient) RunAttached(ctx context.Context, config RunConfig) error {
	id, err := c.createContainer(ctx, config, attachedMode, os.Stderr)
	if err != nil {
		return err
	}
	cmd := c.startCommand(ctx, id, true, true)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	if err != nil {
		c.forceRemove(id)
	}
	return err
}

// RunCaptured runs config without a terminal (no -it) and returns the
// container's combined stdout and stderr. The output of create (the container ID, pull
// progress) is kept out of it; a create failure is returned like a failed
// `run`, with the CLI's message as output.
//
// A caller reads the command's exit status from the error (aw auth status
// treats 1 as "not logged in"), but start fails with its own exit statuses
// too. So the container is not auto-removed: after start, its state shows
// whether the command really ran and exited with that status, and it is then
// removed explicitly. An unknown state is reported as an error, never as the
// command's result.
func (c *ShellClient) RunCaptured(ctx context.Context, config RunConfig) ([]byte, error) {
	var createErr bytes.Buffer
	// No -it: there is no terminal to attach. `run -it` without one was
	// refused by Docker ("cannot attach stdin to a TTY-enabled container"),
	// and a TTY container started with a non-terminal stdin loses its output.
	id, err := c.createContainer(ctx, config, runMode{initProcess: true}, &createErr)
	if err != nil {
		return createErr.Bytes(), err
	}
	defer c.forceRemove(id)

	out, startErr := c.startCommand(ctx, id, true, false).CombinedOutput()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exitErr *exec.ExitError
	if startErr != nil && !errors.As(startErr, &exitErr) {
		return nil, fmt.Errorf("starting container: %w", startErr)
	}
	state, err := c.runState(id)
	if err != nil {
		// %v, not %w: inspect's own exit status must not pass for the
		// command's.
		return nil, fmt.Errorf("checking the container after start: %v", err)
	}
	if !state.ran() {
		return nil, fmt.Errorf("starting container: %s", strings.TrimSpace(string(out)))
	}
	code := 0
	if exitErr != nil {
		code = exitErr.ExitCode()
	}
	if code != state.exitCode {
		return nil, fmt.Errorf("start exited with status %d, but the container exited with %d (state %q): %s",
			code, state.exitCode, state.status, strings.TrimSpace(string(out)))
	}
	return out, startErr
}

type containerRunState struct {
	status    string
	startedAt string
	exitCode  int
}

// ran reports whether the container started and has finished. A container
// that start could not run stays "created" with a zero start time.
func (s containerRunState) ran() bool {
	if s.status == "created" || strings.HasPrefix(s.startedAt, "0001-01-01") || s.startedAt == "" {
		return false
	}
	return s.status == "exited" || s.status == "stopped"
}

func (c *ShellClient) runState(id string) (containerRunState, error) {
	out, err := c.inspectField(id, "{{.State.Status}}|{{.State.StartedAt}}|{{.State.ExitCode}}")
	if err != nil {
		return containerRunState{}, err
	}
	parts := strings.Split(out, "|")
	if len(parts) != 3 {
		return containerRunState{}, fmt.Errorf("unexpected container state %q", out)
	}
	code, err := strconv.Atoi(parts[2])
	if err != nil {
		return containerRunState{}, fmt.Errorf("unexpected container exit code %q", parts[2])
	}
	return containerRunState{status: parts[0], startedAt: parts[1], exitCode: code}, nil
}

// CreateTokenLabel marks each create attempt with a fresh random value, so a
// create that failed or was cancelled after the runtime made the container
// can find and remove exactly that container, never another one (such as an
// existing container whose name collided).
const CreateTokenLabel = "aw.create-token"

// createContainer writes config.EnvVars to a private env-file, runs create
// and deletes the env-file as soon as create returns, so the values never
// appear on a command line and the file exists only while the CLI reads it.
// It returns the container ID. A crash between writing and deleting can leave
// the file behind; it stays readable by the owner only.
func (c *ShellClient) createContainer(ctx context.Context, config RunConfig, mode runMode, stderr io.Writer) (string, error) {
	envFile, removeEnvFile, err := writeEnvFile(config.EnvVars)
	if err != nil {
		return "", err
	}
	defer removeEnvFile()

	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generating create token: %w", err)
	}
	token := fmt.Sprintf("%x", tokenBytes)
	labeled := config
	labeled.Labels = maps.Clone(config.Labels)
	if labeled.Labels == nil {
		labeled.Labels = map[string]string{}
	}
	labeled.Labels[CreateTokenLabel] = token

	cmd := exec.CommandContext(ctx, c.dockerCmd(), buildCreateArgs(labeled, mode, envFile)...)
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = stderr
	err = cmd.Run()
	removeEnvFile()
	if err != nil {
		c.removeByToken(token)
		return "", fmt.Errorf("%s create: %w", c.dockerCmd(), err)
	}
	if id := lastLine(out.String()); id != "" {
		return id, nil
	}
	if ids := c.idsByToken(token); len(ids) == 1 {
		return ids[0], nil
	}
	c.removeByToken(token)
	return "", fmt.Errorf("%s create printed no container ID", c.dockerCmd())
}

// idsByToken lists the containers carrying this create token. It runs
// without the caller's context so it works after a cancellation.
func (c *ShellClient) idsByToken(token string) []string {
	out, err := exec.Command(c.dockerCmd(), "ps", "-a", "-q", "--no-trunc",
		"--filter", "label="+CreateTokenLabel+"="+token).Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

// removeByToken removes whatever container a create attempt made, if any.
func (c *ShellClient) removeByToken(token string) {
	for _, id := range c.idsByToken(token) {
		c.forceRemove(id)
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// startCommand builds `start` for a created container. attach waits for the
// container and relays its exit status and output (signals are proxied);
// interactive also attaches stdin. Without attach, start returns once the
// container runs and prints its ID, which is discarded.
func (c *ShellClient) startCommand(ctx context.Context, id string, attach, interactive bool) *exec.Cmd {
	args := []string{"start"}
	if attach {
		args = append(args, "--attach")
		if interactive {
			args = append(args, "--interactive")
		}
	}
	args = append(args, id)
	return exec.CommandContext(ctx, c.dockerCmd(), args...)
}

// forceRemove removes a container this process created, running or not.
// It runs without the caller's context so it still works after a
// cancellation, and ignores errors: the container may already be gone.
func (c *ShellClient) forceRemove(id string) {
	_ = exec.Command(c.dockerCmd(), "rm", "-f", id).Run()
}
