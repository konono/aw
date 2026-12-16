//go:build integration

package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

const integrationImage = "docker.io/library/debian:trixie-slim"

func integrationRuntime() string {
	if r := os.Getenv("CONTAINER_RUNTIME"); r != "" {
		return r
	}
	if _, err := exec.LookPath("podman"); err == nil {
		return "podman"
	}
	return "docker"
}

func requireRuntime(t *testing.T) string {
	t.Helper()
	runtime := integrationRuntime()
	if _, err := exec.LookPath(runtime); err != nil {
		t.Skipf("%s not found", runtime)
	}
	if out, err := exec.Command(runtime, "pull", "-q", integrationImage).CombinedOutput(); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	return runtime
}

// TestIntegration_EnvFileTransport checks that values pass through the
// env-file unchanged on the real runtime (Docker and Podman read it the same
// way: literally, no quotes or escapes), including an entry at the size
// limit, and that no env-file is left behind.
func TestIntegration_EnvFileTransport(t *testing.T) {
	runtime := requireRuntime(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	overhead := len("BIG") + 2
	env := map[string]string{
		"QUOTED":    `"quoted"`,
		"SINGLE":    `'single'`,
		"UNTERM":    `"unterminated`,
		"BACKSLASH": `back\slash\n`,
		"HASH":      "#hash",
		"SPACES":    " lead and trail ",
		"EQUALS":    "a=b=c",
		"MULTIBYTE": "日本語",
		"EMPTY":     "",
		"SECRET":    "AW-INTTEST-ENVFILE-SECRET",
		"BIG":       strings.Repeat("あ", (MaxEnvFileEntry-overhead)/3) + strings.Repeat("a", (MaxEnvFileEntry-overhead)%3),
	}
	keys := []string{"QUOTED", "SINGLE", "UNTERM", "BACKSLASH", "HASH", "SPACES", "EQUALS", "MULTIBYTE", "EMPTY", "SECRET", "BIG"}
	// Print each value between markers so leading/trailing spaces show.
	script := ""
	for _, k := range keys {
		script += fmt.Sprintf(`printf '%%s=[%%s]\n' %s "$%s"; `, k, k)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := NewShellClient(runtime)
	name := fmt.Sprintf("aw-inttest-envfile-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command(runtime, "rm", "-f", name).Run() })

	var createErr bytes.Buffer
	id, err := c.createContainer(ctx, RunConfig{
		ImageName: integrationImage,
		EnvVars:   env,
		Command:   []string{"sh", "-c", script},
	}, runMode{name: name}, &createErr)
	if err != nil {
		t.Fatalf("create: %v\n%s", err, createErr.String())
	}
	out, err := c.startCommand(ctx, id, true, false).CombinedOutput()
	if err != nil {
		t.Fatalf("start: %v\n%s", err, out)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		k, v, _ := strings.Cut(line, "=[")
		got[k] = strings.TrimSuffix(v, "]")
	}
	for _, k := range keys {
		if got[k] != env[k] {
			t.Errorf("%s: got %q (len %d), want %q (len %d)", k, short(got[k]), len(got[k]), short(env[k]), len(env[k]))
		}
	}

	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "aw-env-") {
			t.Errorf("env-file directory left behind: %s", e.Name())
		}
	}
}

func short(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

// TestIntegration_EnvFileRejectsBeforeCreate checks that an entry over the
// limit or with a line break stops before the runtime creates anything.
func TestIntegration_EnvFileRejectsBeforeCreate(t *testing.T) {
	runtime := requireRuntime(t)
	c := NewShellClient(runtime)
	for name, value := range map[string]string{
		"line break": "a\nb",
		"over limit": strings.Repeat("a", MaxEnvFileEntry),
	} {
		t.Run(name, func(t *testing.T) {
			before := snapshotContainers(runtime)
			_, err := c.RunOneShot(context.Background(), RunConfig{
				ImageName: integrationImage,
				EnvVars:   map[string]string{"K": value},
				Command:   []string{"true"},
			})
			if !errors.Is(err, ErrEnvNotTransportable) {
				t.Fatalf("err = %v", err)
			}
			if after := snapshotContainers(runtime); after != before {
				t.Errorf("a container was created: before %d, after %d", before, after)
			}
		})
	}
}

func snapshotContainers(runtime string) int {
	out, _ := exec.Command(runtime, "ps", "-a", "--filter", "name=aw-snapshot-", "--format", "{{.Names}}").Output()
	return len(strings.Fields(string(out)))
}

// TestIntegration_StartMatchesRun compares RunCaptured (aw auth status) with
// `run --rm --init` without a terminal: same output and exit status, and the
// container is removed afterwards. (The path used to be `run -it`, which
// Docker refuses without a terminal, so every status check there read as
// exit 1.)
func TestIntegration_StartMatchesRun(t *testing.T) {
	runtime := requireRuntime(t)
	c := NewShellClient(runtime)
	for _, tc := range []struct {
		name     string
		script   string
		wantCode int
		wantOuts []string // accepted outputs: stdout and stderr arrive in no fixed order
	}{
		{"success", "echo out; echo err >&2", 0, []string{"out\nerr\n", "err\nout\n"}},
		{"exit 1", "echo not logged in; exit 1", 1, []string{"not logged in\n"}},
		{"exit 7", "exit 7", 7, []string{""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			config := RunConfig{
				ImageName: integrationImage,
				EnvVars:   map[string]string{"SECRET": "AW-INTTEST-START-SECRET"},
				Command:   []string{"sh", "-c", tc.script},
				Labels:    map[string]string{"aw.inttest": "start-matches-run"},
			}

			oldArgs := []string{"run", "--rm", "--init", "--label", "aw.inttest=start-matches-run",
				"-e", "SECRET=x", integrationImage, "sh", "-c", tc.script}
			oldOut, oldErr := exec.CommandContext(ctx, runtime, oldArgs...).CombinedOutput()
			newOut, newErr := c.RunCaptured(ctx, config)

			t.Logf("run:   err=%v out=%q", oldErr, oldOut)
			t.Logf("start: err=%v out=%q", newErr, newOut)
			// Direct expectations first, so both paths failing the same way
			// cannot pass.
			if exitCode(newErr) != tc.wantCode || !slices.Contains(tc.wantOuts, string(newOut)) {
				t.Errorf("start: exit %d output %q, want exit %d output one of %q", exitCode(newErr), newOut, tc.wantCode, tc.wantOuts)
			}
			if exitCode(oldErr) != tc.wantCode || !slices.Contains(tc.wantOuts, string(oldOut)) {
				t.Errorf("run: exit %d output %q, want exit %d output one of %q", exitCode(oldErr), oldOut, tc.wantCode, tc.wantOuts)
			}

			out, _ := exec.Command(runtime, "ps", "-a", "--filter", "label=aw.inttest=start-matches-run", "--format", "{{.Names}}").Output()
			if s := strings.TrimSpace(string(out)); s != "" {
				t.Errorf("containers left behind: %s", s)
				_ = exec.Command("sh", "-c", runtime+" rm -f "+strings.ReplaceAll(s, "\n", " ")).Run()
			}
		})
	}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}


// TestIntegration_CapturedStartFailure: a user missing from the image makes
// start fail before the container runs; RunCaptured must report that as an
// error, not as an exit status aw auth could read as the command's, and leave
// nothing behind. (A missing entrypoint is not such a case: with --init the
// init process starts and exits 1, exactly as `run --init` did.)
func TestIntegration_CapturedStartFailure(t *testing.T) {
	runtime := requireRuntime(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := NewShellClient(runtime).RunCaptured(ctx, RunConfig{
		ImageName: integrationImage,
		User:      "aw-inttest-nosuchuser",
		Command:   []string{"true"},
		Labels:    map[string]string{"aw.inttest": "captured-start-failure"},
	})
	t.Logf("err=%v out=%q", err, out)
	var exitErr *exec.ExitError
	if err == nil || errors.As(err, &exitErr) {
		t.Errorf("err = %v, want an error that is not an exit status", err)
	}
	if left := labeledContainers(runtime, "aw.inttest=captured-start-failure"); left != "" {
		t.Errorf("containers left behind: %s", left)
	}
}

// TestIntegration_CreateNameCollision: create fails because the name is in
// use; the existing container must survive (cleanup goes by this attempt's
// token, not by name).
func TestIntegration_CreateNameCollision(t *testing.T) {
	runtime := requireRuntime(t)
	name := fmt.Sprintf("aw-inttest-collision-%d", time.Now().UnixNano())
	if out, err := exec.Command(runtime, "create", "--name", name, integrationImage, "true").CombinedOutput(); err != nil {
		t.Fatalf("create existing: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(runtime, "rm", "-f", name).Run() })

	err := NewShellClient(runtime).StartDetached(name, RunConfig{
		ImageName: integrationImage,
		EnvVars:   map[string]string{"SECRET": "AW-INTTEST-COLLISION-SECRET"},
		Command:   []string{"true"},
	})
	if err == nil {
		t.Fatal("expected a name collision error")
	}
	if out, err := exec.Command(runtime, "inspect", "--format", "{{.Name}}", name).CombinedOutput(); err != nil {
		t.Errorf("existing container was removed: %v\n%s", err, out)
	}
}

func labeledContainers(runtime, label string) string {
	out, _ := exec.Command(runtime, "ps", "-a", "--filter", "label="+label, "--format", "{{.Names}}").Output()
	return strings.TrimSpace(string(out))
}
