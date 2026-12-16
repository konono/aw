package docker

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxEnvFileEntry is the largest env-file line aw writes, counted in UTF-8
// bytes as KEY=VALUE plus the trailing newline. Docker reads --env-file with a
// bufio.Scanner whose default token limit is 64 KiB; 60 KiB leaves headroom.
const MaxEnvFileEntry = 60 * 1024

// ErrEnvNotTransportable reports a container environment entry that an
// env-file cannot carry unchanged. The error names the variable and the
// reason only; it never includes the value.
var ErrEnvNotTransportable = errors.New("environment variable cannot be passed to the container")

// envFileHint is appended to transport errors: how to pass such a value
// without putting it on the command line or baking it into an image.
const envFileHint = "put the value in a file, mount it read-only (profile mounts) and point the tool at the file"

// ValidateRunEnv checks that every entry can be written to an env-file and
// read back unchanged by docker and podman: they read one KEY=VALUE per line,
// literally (no quotes or escapes), skip lines starting with '#', trim
// leading whitespace and reject keys containing whitespace.
func ValidateRunEnv(env map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(env)) {
		if reason := envKeyProblem(key); reason != "" {
			return fmt.Errorf("%w: the name %q %s", ErrEnvNotTransportable, key, reason)
		}
		value := env[key]
		if reason := envValueProblem(value); reason != "" {
			return fmt.Errorf("%w: %q: the value %s; %s", ErrEnvNotTransportable, key, reason, envFileHint)
		}
		if n := len(key) + 1 + len(value) + 1; n > MaxEnvFileEntry {
			return fmt.Errorf("%w: %q: the entry is %d bytes, over the %d-byte limit; %s", ErrEnvNotTransportable, key, n, MaxEnvFileEntry, envFileHint)
		}
	}
	return nil
}

func envKeyProblem(key string) string {
	switch {
	case key == "":
		return "is empty"
	case !utf8.ValidString(key):
		return "is not valid UTF-8"
	case strings.HasPrefix(key, "#"):
		return "starts with '#'"
	case strings.Contains(key, "="):
		return "contains '='"
	case strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return "contains whitespace or a control character"
	case strings.ContainsFunc(key, func(r rune) bool { return unicode.Is(unicode.Cf, r) }):
		// Includes U+FEFF: docker strips a byte order mark at the start of
		// the file, which would rename the first key (or empty it and echo
		// the whole line, value included, in its error).
		return "contains an invisible format character (e.g. a byte order mark)"
	}
	return ""
}

func envValueProblem(value string) string {
	switch {
	case strings.ContainsAny(value, "\r\n"):
		return "contains a line break"
	case strings.ContainsRune(value, 0):
		return "contains a NUL byte"
	case !utf8.ValidString(value):
		return "is not valid UTF-8"
	}
	return ""
}

// writeEnvFile validates env and writes it to an owner-only file in a new
// owner-only directory. remove deletes both and is safe to call more than
// once. An empty env writes nothing and returns an empty path.
func writeEnvFile(env map[string]string) (path string, remove func(), err error) {
	if err := ValidateRunEnv(env); err != nil {
		return "", func() {}, err
	}
	if len(env) == 0 {
		return "", func() {}, nil
	}
	dir, err := os.MkdirTemp("", "aw-env-")
	if err != nil {
		return "", func() {}, fmt.Errorf("creating env-file directory: %w", err)
	}
	remove = func() { _ = os.RemoveAll(dir) }
	if err := restrictToOwner(dir); err != nil {
		remove()
		return "", func() {}, fmt.Errorf("making env-file directory private: %w", err)
	}
	var b strings.Builder
	for _, key := range slices.Sorted(maps.Keys(env)) {
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(env[key])
		b.WriteByte('\n')
	}
	path = filepath.Join(dir, "env")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		remove()
		return "", func() {}, fmt.Errorf("creating env-file: %w", err)
	}
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		remove()
		return "", func() {}, fmt.Errorf("writing env-file: %w", err)
	}
	if err := f.Close(); err != nil {
		remove()
		return "", func() {}, fmt.Errorf("writing env-file: %w", err)
	}
	return path, remove, nil
}
