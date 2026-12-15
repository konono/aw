//go:build integration

package image

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/profile"
)

// TestIntegration_SSHKeysNotCommitted mounts a fake host ~/.ssh the way
// mount_ssh does, checks that ssh can use the copied key, then commits the
// container like `aw save` and checks that the key is not in the image.
//
//	go test -v -tags integration -timeout 15m ./internal/image/ -run TestIntegration_SSHKeysNotCommitted
func TestIntegration_SSHKeysNotCommitted(t *testing.T) {
	runtime := detectRuntime()
	const marker = "AW-TEST-PRIVATE-KEY-MARKER"

	cenv := containerenv.Default()
	buildDir, cleanup, err := PrepareBuildContext("", profile.OSDebian13, cenv)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	imageName := "aw-inttest-ssh"
	buildImage(t, runtime, imageName, buildDir, toolBuildArgs(""))
	t.Cleanup(func() { removeImage(runtime, imageName) })

	sshDir := t.TempDir()
	// World-readable so the container user can read it under any UID mapping.
	if err := os.WriteFile(filepath.Join(sshDir, "id_test"), []byte(marker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sshDir, 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, runtime, "run", "-d",
		"-v", sshDir+":"+cenv.SSHHostDir()+":ro", imageName, "sleep", "600").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	containerID := strings.TrimSpace(string(out))
	t.Cleanup(func() { removeContainer(runtime, containerID) })

	// aw-init runs before the command; wait until the key is in place.
	var got string
	for i := 0; i < 30; i++ {
		b, _ := exec.CommandContext(ctx, runtime, "exec", containerID, "sh", "-c",
			"readlink ~/.ssh; stat -c %a ~/.ssh/id_test; cat ~/.ssh/id_test").CombinedOutput()
		got = string(b)
		if strings.Contains(got, marker) {
			break
		}
		time.Sleep(time.Second)
	}
	if !strings.Contains(got, "/dev/shm/aw-ssh-") || !strings.Contains(got, "600") || !strings.Contains(got, marker) {
		t.Fatalf("~/.ssh should link to /dev/shm with the key at mode 600:\n%s", got)
	}

	saved := "aw-inttest-ssh-saved"
	if out, err := exec.CommandContext(ctx, runtime, "commit", containerID, saved).CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	t.Cleanup(func() { removeImage(runtime, saved) })

	// Search the committed filesystem without the entrypoint, so nothing
	// recreates the key before we look.
	assertMarkerAbsent(ctx, t, runtime, saved, marker)

	// Launching the saved image without mount_ssh must still give a usable
	// ~/.ssh rather than a dangling link.
	b, err := exec.CommandContext(ctx, runtime, "run", "--rm", "-e", "SSH_AUTH_SOCK=/tmp/none", saved, "sh", "-c",
		"test -d ~/.ssh && test -w ~/.ssh && echo ok").CombinedOutput()
	if err != nil || !strings.Contains(string(b), "ok") {
		t.Errorf("saved image without mount_ssh: %v\n%s", err, b)
	}

	t.Run("NoTmpfs", func(t *testing.T) {
		// Without /dev/shm the keys have nowhere safe to go: startup must fail
		// and nothing may be copied into the home directory.
		name := "aw-inttest-ssh-noshm"
		out, err := exec.CommandContext(ctx, runtime, "run", "--name", name, "--ipc=none",
			"-v", sshDir+":"+cenv.SSHHostDir()+":ro", imageName, "true").CombinedOutput()
		t.Cleanup(func() { removeContainer(runtime, name) })
		if err == nil {
			t.Fatalf("startup should fail without a /dev/shm tmpfs:\n%s", out)
		}
		if !strings.Contains(string(out), "mount_ssh needs /dev/shm") {
			t.Errorf("missing the /dev/shm error message:\n%s", out)
		}
		committed := "aw-inttest-ssh-noshm-saved"
		if out, err := exec.CommandContext(ctx, runtime, "commit", name, committed).CombinedOutput(); err != nil {
			t.Fatalf("commit: %v\n%s", err, out)
		}
		t.Cleanup(func() { removeImage(runtime, committed) })
		assertMarkerAbsent(ctx, t, runtime, committed, marker)
	})

	t.Run("ShmTooSmall", func(t *testing.T) {
		// A key larger than /dev/shm must stop startup instead of leaving a
		// partial copy behind.
		bigDir := t.TempDir()
		big := strings.Repeat(marker+"\n", 1024) // ~27 KiB
		if err := os.WriteFile(filepath.Join(bigDir, "id_big"), []byte(big), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(bigDir, 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(ctx, runtime, "run", "--rm", "--shm-size=16k",
			"-v", bigDir+":"+cenv.SSHHostDir()+":ro", imageName, "true").CombinedOutput()
		if err == nil {
			t.Fatalf("startup should fail when the keys do not fit in /dev/shm:\n%s", out)
		}
		if !strings.Contains(string(out), "KiB free but the SSH keys need") {
			t.Errorf("missing the /dev/shm space error message:\n%s", out)
		}
	})

	// Fixtures that swap in a failing tool, so the failure is certain. Each
	// passes the space check and must stop startup before the command runs and
	// before the existing ~/.ssh is replaced.
	t.Run("CopyFails", func(t *testing.T) {
		// cp fails on the /dev/shm copy, as a full /dev/shm would.
		assertKeySetupFails(ctx, t, runtime, imageName, cenv, sshDir, "cp",
			"#!/bin/sh\nfor a; do last=$a; done\n"+
				"case $last in /dev/shm/aw-ssh-*) echo 'cp: No space left on device' >&2; exit 1;; esac\n"+
				"exec /bin/cp \"$@\"\n")
	})
	t.Run("ListFails", func(t *testing.T) {
		// find lists the entries and then exits non-zero.
		assertKeySetupFails(ctx, t, runtime, imageName, cenv, sshDir, "find",
			"#!/bin/sh\ncase \"$1\" in */.ssh-host) /usr/bin/find \"$@\"; echo 'find: simulated error' >&2; exit 1;; esac\n"+
				"exec /usr/bin/find \"$@\"\n")
	})

	t.Run("UnreadableSkipped", func(t *testing.T) {
		// A host file the container user cannot read is skipped; the readable
		// key is still copied and startup goes on.
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "id_test"), []byte(marker+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "id_other"), []byte("other\n"), 0o000); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := exec.CommandContext(ctx, runtime, "run", "--rm",
			"-v", dir+":"+cenv.SSHHostDir()+":ro", imageName, "sh", "-c",
			"cat ~/.ssh/id_test; test ! -e ~/.ssh/id_other && echo skipped").CombinedOutput()
		out := string(b)
		if err != nil {
			t.Fatalf("startup should succeed: %v\n%s", err, out)
		}
		if !hasLine(out, marker) || !hasLine(out, "skipped") {
			t.Errorf("the readable key should be copied and the unreadable one skipped:\n%s", out)
		}
		if !strings.Contains(out, "Skipping .ssh-host/id_other") {
			t.Errorf("missing the skip notice:\n%s", out)
		}
	})

	t.Run("DanglingLink", func(t *testing.T) {
		// An image saved by aw keeps the ~/.ssh link but not its /dev/shm
		// target. With agent forwarding it must get a real, writable ~/.ssh.
		fixtureDir := t.TempDir()
		dockerfile := "FROM " + imageName + "\nUSER root\n" +
			"RUN rm -rf " + cenv.SSHDir() + " " + cenv.SSHHostDir() +
			" && ln -s /dev/shm/aw-ssh-gone " + cenv.SSHDir() +
			" && chown -h " + cenv.User + " " + cenv.SSHDir() + "\n" +
			"USER " + cenv.User + "\n"
		if err := os.WriteFile(filepath.Join(fixtureDir, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
			t.Fatal(err)
		}
		fixture := "aw-inttest-ssh-dangling"
		buildImage(t, runtime, fixture, fixtureDir, nil)
		t.Cleanup(func() { removeImage(runtime, fixture) })

		b, err := exec.CommandContext(ctx, runtime, "run", "--rm", "-e", "SSH_AUTH_SOCK=/tmp/none", fixture, "sh", "-c",
			"test ! -L ~/.ssh && test -d ~/.ssh && test -w ~/.ssh && test -f ~/.ssh/config && echo ok").CombinedOutput()
		if err != nil || !strings.Contains(string(b), "ok") {
			t.Errorf("~/.ssh should be a real writable directory with a config: %v\n%s", err, b)
		}
	})
}

// assertMarkerAbsent greps the image's filesystem as root for marker and
// fails if it is found or the search itself fails.
func assertMarkerAbsent(ctx context.Context, t *testing.T, runtime, image, marker string) {
	t.Helper()
	b, err := exec.CommandContext(ctx, runtime, "run", "--rm", "--user", "0", "--entrypoint", "sh", image, "-c",
		"grep -rlF "+marker+" / --exclude-dir=proc --exclude-dir=sys --exclude-dir=dev; echo \"rc=$?\"").CombinedOutput()
	if err != nil {
		t.Fatalf("inspect %s: %v\n%s", image, err, b)
	}
	out := string(b)
	switch {
	case strings.HasSuffix(strings.TrimSpace(out), "rc=1"):
	case strings.HasSuffix(strings.TrimSpace(out), "rc=0"):
		t.Errorf("the private key is in %s:\n%s", image, out)
	default:
		t.Errorf("searching %s failed:\n%s", image, out)
	}
}

// hasLine reports whether out has a line equal to want, ignoring surrounding
// space. The entrypoint echoes the command first, so substrings would match it.
func hasLine(out, want string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}

// assertKeySetupFails builds a fixture that replaces tool with wrapper and has
// a real ~/.ssh, starts it with the keys in sshDir, and checks that startup
// fails before the command runs and leaves that ~/.ssh in place.
func assertKeySetupFails(ctx context.Context, t *testing.T, runtime, base string, cenv containerenv.Config, sshDir, tool, wrapper string) {
	t.Helper()
	fixtureDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(fixtureDir, tool), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	dockerfile := "FROM " + base + "\nUSER root\nCOPY " + tool + " /usr/local/bin/" + tool + "\n" +
		"RUN chmod 755 /usr/local/bin/" + tool + " && mkdir -p " + cenv.SSHDir() +
		" && touch " + cenv.SSHDir() + "/old-config && chown -R " + cenv.User + " " + cenv.SSHDir() + "\n" +
		"USER " + cenv.User + "\n"
	if err := os.WriteFile(filepath.Join(fixtureDir, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture := "aw-inttest-ssh-fail-" + tool
	buildImage(t, runtime, fixture, fixtureDir, nil)
	t.Cleanup(func() { removeImage(runtime, fixture) })

	name := fixture + "-run"
	out, err := exec.CommandContext(ctx, runtime, "run", "--name", name,
		"-v", sshDir+":"+cenv.SSHHostDir()+":ro", fixture, "sh", "-c", "echo COMMAND-RAN").CombinedOutput()
	t.Cleanup(func() { removeContainer(runtime, name) })
	if err == nil {
		t.Fatalf("startup should fail when %s fails:\n%s", tool, out)
	}
	if hasLine(string(out), "COMMAND-RAN") {
		t.Errorf("the command ran after %s failed:\n%s", tool, out)
	}
	if !strings.Contains(string(out), "could not copy") {
		t.Errorf("missing the copy error message:\n%s", out)
	}

	committed := fixture + "-saved"
	if out, err := exec.CommandContext(ctx, runtime, "commit", name, committed).CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	t.Cleanup(func() { removeImage(runtime, committed) })
	b, err := exec.CommandContext(ctx, runtime, "run", "--rm", "--entrypoint", "sh", committed, "-c",
		"test ! -L "+cenv.SSHDir()+" && test -f "+cenv.SSHDir()+"/old-config && echo kept").CombinedOutput()
	if err != nil || !hasLine(string(b), "kept") {
		t.Errorf("the existing ~/.ssh should be left alone: %v\n%s", err, b)
	}
}
