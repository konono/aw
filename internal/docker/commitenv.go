package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// CommitEnv is the environment in a container's config next to the one in
// the config of the image the container was created from.
type CommitEnv struct {
	Container []string
	Image     []string
}

// InspectCommitEnv reads both environments for containerID. The image is
// looked up by the container's image ID, not by a tag that may have moved.
func (c *ShellClient) InspectCommitEnv(ctx context.Context, containerID string) (CommitEnv, error) {
	out, err := exec.CommandContext(ctx, c.dockerCmd(), "inspect", "--type", "container",
		"--format", "{{.Image}}", containerID).Output()
	if err != nil {
		return CommitEnv{}, fmt.Errorf("inspecting container %q: %w", containerID, err)
	}
	imageID := strings.TrimSpace(string(out))
	if imageID == "" {
		return CommitEnv{}, fmt.Errorf("container %q has no image ID", containerID)
	}
	containerEnv, err := c.inspectEnv(ctx, "container", containerID)
	if err != nil {
		return CommitEnv{}, err
	}
	imageEnv, err := c.inspectEnv(ctx, "image", imageID)
	if err != nil {
		return CommitEnv{}, err
	}
	return CommitEnv{Container: containerEnv, Image: imageEnv}, nil
}

func (c *ShellClient) inspectEnv(ctx context.Context, kind, ref string) ([]string, error) {
	out, err := exec.CommandContext(ctx, c.dockerCmd(), "inspect", "--type", kind,
		"--format", "{{json .Config.Env}}", ref).Output()
	if err != nil {
		return nil, fmt.Errorf("inspecting %s %q: %w", kind, ref, err)
	}
	var env []string
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("parsing the environment of %s %q: %w", kind, ref, err)
	}
	return env, nil
}

// EnvRestoreChanges returns the commit changes ("ENV ..." instructions) that
// put the environment of a committed image back to that of the image the
// container came from. A commit otherwise keeps every variable the container
// was started with, including secrets passed with -e.
//
// A variable the image also has gets the image's value back. A variable the
// image does not have cannot be removed by a commit change, so it is left
// with an empty value; note that, unlike for aw's own scripts, an empty
// variable is not the same as an unset one for every program. Variables for
// which keep returns true are left out so the caller can set them itself.
func EnvRestoreChanges(env CommitEnv, keep func(key string) bool) ([]string, error) {
	containerEnv, err := parseEnv(env.Container)
	if err != nil {
		return nil, fmt.Errorf("container environment: %w", err)
	}
	imageEnv, err := parseEnv(env.Image)
	if err != nil {
		return nil, fmt.Errorf("image environment: %w", err)
	}
	var changes []string
	for _, key := range slices.Sorted(maps.Keys(containerEnv)) {
		if keep != nil && keep(key) {
			continue
		}
		imageVal, inImage := imageEnv[key]
		if inImage && imageVal == containerEnv[key] {
			continue
		}
		change, err := EnvChange(key, imageVal)
		if err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func parseEnv(env []string) (map[string]string, error) {
	m := make(map[string]string, len(env))
	for i, kv := range env {
		// The entry may hold a secret value, so errors name only its index.
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, fmt.Errorf("malformed entry #%d: no '=' separator", i)
		}
		if key == "" {
			return nil, fmt.Errorf("malformed entry #%d: empty variable name", i)
		}
		m[key] = val
	}
	return m, nil
}

// EnvChange encodes an "ENV key=value" commit change that keeps value exactly:
// it is double-quoted with \, " and $ escaped so nothing is expanded. A commit
// change is a single line, so a value with a line break cannot be expressed
// and is an error rather than something silently altered.
func EnvChange(key, value string) (string, error) {
	if key == "" || strings.ContainsAny(key, "= \t\r\n\"'\\$") {
		return "", fmt.Errorf("environment variable name %q cannot be written as a commit change", key)
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("the value of %s contains a line break, which a commit change cannot hold", key)
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(value)
	return fmt.Sprintf(`ENV %s="%s"`, key, escaped), nil
}

// ContainerdImageStore reports whether the daemon stores images in the
// containerd image store. Docker's classic store records the container's
// original configuration, environment included, in the committed image's
// container_config, where a commit change cannot reach it. Podman has no
// such field: a podman runtime, or a docker CLI connected to a Podman engine,
// reports true.
func (c *ShellClient) ContainerdImageStore(ctx context.Context) (bool, error) {
	if strings.Contains(filepath.Base(c.dockerCmd()), "podman") {
		return true, nil
	}
	// The docker CLI can talk to a Podman engine (podman machine, a Podman
	// socket); Podman stores commits the same way whichever client asks.
	if out, err := exec.CommandContext(ctx, c.dockerCmd(), "version", "--format", "{{json .Server.Components}}").Output(); err == nil && IsPodmanEngine(out) {
		return true, nil
	}
	out, err := exec.CommandContext(ctx, c.dockerCmd(), "info", "--format", "{{json .DriverStatus}}").Output()
	if err != nil {
		return false, fmt.Errorf("reading the docker image store: %w", err)
	}
	return ParseContainerdImageStore(out)
}

// IsPodmanEngine reports whether `docker version --format
// '{{json .Server.Components}}'` names a "Podman Engine" component. Output it
// cannot parse counts as not Podman, leaving the decision to docker info.
func IsPodmanEngine(out []byte) bool {
	var components []struct{ Name string }
	if err := json.Unmarshal(bytes.TrimSpace(out), &components); err != nil {
		return false
	}
	for _, c := range components {
		if c.Name == "Podman Engine" {
			return true
		}
	}
	return false
}

// ParseContainerdImageStore reads `docker info --format '{{json .DriverStatus}}'`
// and looks for the ["driver-type", "io.containerd.snapshotter.v1"] pair that
// Docker documents for the containerd image store.
func ParseContainerdImageStore(out []byte) (bool, error) {
	var status [][]string
	if err := json.Unmarshal(bytes.TrimSpace(out), &status); err != nil {
		return false, errors.New("unexpected docker info DriverStatus format")
	}
	for _, kv := range status {
		if len(kv) == 2 && kv[0] == "driver-type" && kv[1] == "io.containerd.snapshotter.v1" {
			return true, nil
		}
	}
	return false, nil
}

// RuntimeEnvNames lists, sorted, the variables whose container value differs
// from the image's (overridden or container-only): the values a commit would
// carry over in container_config on a store that keeps it.
func RuntimeEnvNames(env CommitEnv) ([]string, error) {
	container, err := parseEnv(env.Container)
	if err != nil {
		return nil, fmt.Errorf("container environment: %w", err)
	}
	image, err := parseEnv(env.Image)
	if err != nil {
		return nil, fmt.Errorf("image environment: %w", err)
	}
	var names []string
	for k, v := range container {
		if iv, ok := image[k]; !ok || iv != v {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names, nil
}
