package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"slices"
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
