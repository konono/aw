//go:build !windows

package docker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeCLI is a docker CLI stand-in. It logs each invocation, copies the
// --env-file it receives (proving the file exists while create runs), and
// answers start/inspect from files in its directory.
type fakeCLI struct {
	t   *testing.T
	dir string
	bin string
}

func newFakeCLI(t *testing.T) *fakeCLI {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
d="` + dir + `"
echo "$*" >> "$d/log"
case "$1" in
create)
  prev=""
  for a in "$@"; do
    if [ "$prev" = "--env-file" ]; then
      cp "$a" "$d/envcopy"
      echo "$a" > "$d/envpath"
      ls -ld "$(dirname "$a")" | cut -c1-10 > "$d/envdirmode"
    fi
    case "$a" in aw.create-token=*) echo "${a#aw.create-token=}" > "$d/token" ;; esac
    prev="$a"
  done
  # The runtime made the container unless create fails before it.
  [ -f "$d/create_fail" ] && [ ! -f "$d/create_made" ] && { echo "create failed" >&2; exit 125; }
  touch "$d/made"
  [ -f "$d/create_sleep" ] && exec sleep 5
  [ -f "$d/create_fail" ] && { echo "create failed after making it" >&2; exit 125; }
  echo "pulling image" >&2
  [ -f "$d/create_no_id" ] || echo "cid123"
  ;;
ps)
  # ps -a -q --no-trunc --filter label=aw.create-token=<token>
  want="label=aw.create-token=$(cat "$d/token" 2>/dev/null)"
  [ -f "$d/made" ] && [ "$6" = "$want" ] && echo "cid123"
  ;;
start)
  echo "container output"
  [ -f "$d/start_out" ] && cat "$d/start_out" >&2
  exit "$(cat "$d/start_exit" 2>/dev/null || echo 0)"
  ;;
inspect)
  [ -f "$d/inspect_fail" ] && { echo "Error: no such container" >&2; exit 1; }
  if [ -f "$d/state" ]; then cat "$d/state"; else echo "exited|2026-01-01T00:00:00Z|$(cat "$d/start_exit" 2>/dev/null || echo 0)"; fi
  ;;
esac
exit 0
`
	bin := filepath.Join(dir, "docker")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return &fakeCLI{t: t, dir: dir, bin: bin}
}

func (f *fakeCLI) set(name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeCLI) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(f.dir, name))
	return string(b)
}

func (f *fakeCLI) calls() []string {
	log := strings.TrimSpace(f.read("log"))
	if log == "" {
		return nil
	}
	return strings.Split(log, "\n")
}

func (f *fakeCLI) client() *ShellClient { return &ShellClient{DockerPath: f.bin} }

func secretConfig() RunConfig {
	return RunConfig{ImageName: "img", EnvVars: map[string]string{"API_KEY": envSecret}, Command: []string{"tool"}}
}

// checkEnvTransport verifies the create call took the env through a private
// env-file that no longer exists, and no call carried the value.
func (f *fakeCLI) checkEnvTransport() {
	f.t.Helper()
	for _, c := range f.calls() {
		if strings.Contains(c, envSecret) {
			f.t.Errorf("value on a command line: %q", c)
		}
	}
	if got := f.read("envcopy"); got != "API_KEY="+envSecret+"\n" {
		f.t.Errorf("env-file content = %q", got)
	}
	if got := strings.TrimSpace(f.read("envdirmode")); got != "drwx------" {
		f.t.Errorf("env-file directory mode = %q, want drwx------", got)
	}
	path := strings.TrimSpace(f.read("envpath"))
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		f.t.Errorf("env-file directory left behind: %v", err)
	}
}

func TestRunCaptured_EnvFileAndOutput(t *testing.T) {
	f := newFakeCLI(t)
	out, err := f.client().RunCaptured(context.Background(), secretConfig())
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "container output\n" {
		t.Errorf("output = %q; the create ID and pull progress must stay out", out)
	}
	f.checkEnvTransport()
	calls := f.calls()
	// Not auto-removed: the state is read after start, then removed.
	if len(calls) != 4 || !strings.HasPrefix(calls[0], "create -it --init ") ||
		calls[1] != "start --attach --interactive cid123" ||
		!strings.HasPrefix(calls[2], "inspect ") || calls[3] != "rm -f cid123" {
		t.Errorf("calls = %q", calls)
	}
	if strings.Contains(calls[0], "--rm") {
		t.Errorf("captured create must not auto-remove: %q", calls[0])
	}
}

func TestRunCaptured_CommandExitStatusKept(t *testing.T) {
	f := newFakeCLI(t)
	f.set("start_exit", "1")
	out, err := f.client().RunCaptured(context.Background(), secretConfig())
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("err = %v, want exit status 1", err)
	}
	if string(out) != "container output\n" {
		t.Errorf("output = %q", out)
	}
	if calls := f.calls(); calls[len(calls)-1] != "rm -f cid123" {
		t.Errorf("container not removed: %q", calls)
	}
}

// TestRunCaptured_StartFailuresAreNotExitStatuses covers start failing with
// status 1 (which aw auth would read as "not logged in") in every state
// that does not prove the command ran and exited 1.
func TestRunCaptured_StartFailuresAreNotExitStatuses(t *testing.T) {
	tests := []struct {
		name  string
		state string // "" = inspect fails (container gone or unreadable)
	}{
		{"never started", "created|0001-01-01T00:00:00Z|0"},
		{"podman zero time", "created|0001-01-01 00:00:00 +0000 UTC|0"},
		{"gone after start failed", ""},
		{"still running", "running|2026-01-01T00:00:00Z|0"},
		{"different exit code", "exited|2026-01-01T00:00:00Z|0"},
		{"garbled state", "exited"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeCLI(t)
			f.set("start_exit", "1")
			f.set("start_out", "start failed")
			if tt.state == "" {
				f.set("inspect_fail", "")
			} else {
				f.set("state", tt.state)
			}
			_, err := f.client().RunCaptured(context.Background(), secretConfig())
			var exitErr *exec.ExitError
			if err == nil || errors.As(err, &exitErr) {
				t.Fatalf("err = %v, want an error that is not an exit status", err)
			}
			if calls := f.calls(); calls[len(calls)-1] != "rm -f cid123" {
				t.Errorf("container not removed: %q", calls)
			}
		})
	}
}

func TestRunCaptured_CreateFailure(t *testing.T) {
	f := newFakeCLI(t)
	f.set("create_fail", "")
	out, err := f.client().RunCaptured(context.Background(), secretConfig())
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 125 {
		t.Fatalf("err = %v, want exit status 125", err)
	}
	if !strings.Contains(string(out), "create failed") {
		t.Errorf("output = %q", out)
	}
	for _, c := range f.calls() {
		if strings.HasPrefix(c, "rm") || strings.HasPrefix(c, "start") {
			t.Errorf("unexpected call after a failed create that made nothing: %q", c)
		}
	}
	f.checkEnvTransport()
}

// TestCreate_FailureAfterMakingRemovesOnlyThatContainer: create exits
// non-zero after the runtime made the container (e.g. a lost response). The
// container is found by this attempt's token and removed.
func TestCreate_FailureAfterMakingRemovesOnlyThatContainer(t *testing.T) {
	f := newFakeCLI(t)
	f.set("create_fail", "")
	f.set("create_made", "")
	if err := f.client().RunAttached(context.Background(), secretConfig()); err == nil {
		t.Fatal("expected an error")
	}
	calls := f.calls()
	token := strings.TrimSpace(f.read("token"))
	if token == "" || len(calls) != 3 ||
		calls[1] != "ps -a -q --no-trunc --filter label=aw.create-token="+token ||
		calls[2] != "rm -f cid123" {
		t.Errorf("calls = %q", calls)
	}
}

// TestCreate_NameCollisionRemovesNothing: create fails because the name is
// taken by an existing container, which has no token of this attempt.
func TestCreate_NameCollisionRemovesNothing(t *testing.T) {
	f := newFakeCLI(t)
	f.set("create_fail", "")
	if err := f.client().StartDetached("aw-existing", secretConfig()); err == nil {
		t.Fatal("expected an error")
	}
	for _, c := range f.calls() {
		if strings.HasPrefix(c, "rm") {
			t.Errorf("removed a container it did not make: %q", c)
		}
	}
}

func TestCreate_CancelledRemovesContainer(t *testing.T) {
	f := newFakeCLI(t)
	f.set("create_sleep", "")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := f.client().RunOneShot(ctx, secretConfig()); err == nil {
		t.Fatal("expected an error")
	}
	calls := f.calls()
	if calls[len(calls)-1] != "rm -f cid123" {
		t.Errorf("cancelled create left the container: %q", calls)
	}
	f.checkEnvTransport()
}

func TestCreate_NoIDFoundByToken(t *testing.T) {
	f := newFakeCLI(t)
	f.set("create_no_id", "")
	if err := f.client().StartDetached("aw-x", secretConfig()); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	if calls[len(calls)-1] != "start cid123" {
		t.Errorf("calls = %q", calls)
	}
}

func TestCreate_TokenIsUniquePerAttempt(t *testing.T) {
	f := newFakeCLI(t)
	c := f.client()
	if err := c.StartDetached("a", secretConfig()); err != nil {
		t.Fatal(err)
	}
	first := f.read("token")
	if err := c.StartDetached("b", secretConfig()); err != nil {
		t.Fatal(err)
	}
	if second := f.read("token"); first == "" || first == second {
		t.Errorf("tokens %q and %q", first, second)
	}
}

func TestRun_InvalidEnvNeverCallsCLI(t *testing.T) {
	f := newFakeCLI(t)
	for _, env := range []map[string]string{
		{"PEM": envSecret + "\nline2"},
		{"\uFEFFAPI_KEY": envSecret},
		{"\uFEFF": envSecret},
	} {
		checkRejectedBeforeCLI(t, f, RunConfig{ImageName: "img", EnvVars: env})
	}
}

func checkRejectedBeforeCLI(t *testing.T, f *fakeCLI, config RunConfig) {
	t.Helper()
	c := f.client()
	if _, err := c.RunCaptured(context.Background(), config); !errors.Is(err, ErrEnvNotTransportable) {
		t.Errorf("RunCaptured err = %v", err)
	}
	if err := c.RunAttached(context.Background(), config); !errors.Is(err, ErrEnvNotTransportable) {
		t.Errorf("RunAttached err = %v", err)
	}
	if _, err := c.RunOneShot(context.Background(), config); !errors.Is(err, ErrEnvNotTransportable) {
		t.Errorf("RunOneShot err = %v", err)
	}
	err := c.StartDetached("aw-x", config)
	if !errors.Is(err, ErrEnvNotTransportable) {
		t.Errorf("StartDetached err = %v", err)
	} else if strings.Contains(err.Error(), envSecret) {
		t.Errorf("error leaks the value: %v", err)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Errorf("CLI called despite invalid env: %q", calls)
	}
}

func TestRunOneShot_CreateThenAttach(t *testing.T) {
	f := newFakeCLI(t)
	name, err := f.client().RunOneShot(context.Background(), secretConfig())
	if err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "create --name "+name+" ") || calls[1] != "start --attach cid123" {
		t.Errorf("calls = %q", calls)
	}
	f.checkEnvTransport()
}

func TestRunOneShot_FailureReturnsNameForCleanup(t *testing.T) {
	f := newFakeCLI(t)
	f.set("start_exit", "2")
	name, err := f.client().RunOneShot(context.Background(), secretConfig())
	if err == nil || name == "" {
		t.Fatalf("got %q, %v", name, err)
	}
	for _, c := range f.calls() {
		if strings.HasPrefix(c, "rm") {
			t.Errorf("RunOneShot removed the container itself (caller's job): %q", c)
		}
	}
}

func TestStartDetached_StartFailureRemovesContainer(t *testing.T) {
	f := newFakeCLI(t)
	f.set("start_exit", "1")
	if err := f.client().StartDetached("aw-x", secretConfig()); err == nil {
		t.Fatal("expected an error")
	}
	calls := f.calls()
	if len(calls) != 3 || calls[1] != "start cid123" || calls[2] != "rm -f cid123" {
		t.Errorf("calls = %q", calls)
	}
	f.checkEnvTransport()
}

func TestRunAttached_FailureRemovesContainer(t *testing.T) {
	f := newFakeCLI(t)
	f.set("start_exit", "3")
	err := f.client().RunAttached(context.Background(), secretConfig())
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("err = %v, want exit status 3", err)
	}
	calls := f.calls()
	if calls[len(calls)-1] != "rm -f cid123" {
		t.Errorf("calls = %q", calls)
	}
}
