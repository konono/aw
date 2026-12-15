package reaper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const dumpCommandTimeout = 5 * time.Second

func DumpDir() string {
	return filepath.Join(ReaperDir(), "dumps")
}

func shouldCollectDump(exitCode int, collectLogs string) bool {
	switch collectLogs {
	case "always":
		return true
	case "never":
		return false
	case "on_failure", "":
		return exitCode != 0
	default:
		return exitCode != 0
	}
}

// Dumps can hold secrets: logs print whatever the tool printed, and inspect
// output describes how the container was started. They are kept owner-only.
const (
	dumpDirMode  os.FileMode = 0o700
	dumpFileMode os.FileMode = 0o600
)

// dumpItem is one file in a dump. redact, when set, rewrites the collected
// output before it is written; if it fails, a placeholder is written instead
// of the raw output.
type dumpItem struct {
	filename string
	collect  func(ctx context.Context) ([]byte, error)
	redact   func([]byte) ([]byte, error)
}

func collectDump(runtime, containerName string, exitCode int, collectLogs string) string {
	// Fix the permissions of dumps written by older versions on every exit,
	// not only when a new dump is due.
	root := DumpDir()
	if err := protectDumps(root); err != nil {
		log.Printf("reaper: protecting dumps: %v", err)
		// Without a private root a new dump would be readable by others.
		return ""
	}
	if !shouldCollectDump(exitCode, collectLogs) {
		return ""
	}

	ts := time.Now().Format("2006-01-02T15-04-05")
	dir := filepath.Join(root, fmt.Sprintf("%s-%s", ts, containerName))
	if err := makePrivateDir(dir); err != nil {
		log.Printf("reaper: creating dump dir: %v", err)
		return ""
	}

	items := []dumpItem{
		{
			filename: "logs.txt",
			collect: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, runtime, "logs", containerName).CombinedOutput()
			},
		},
		{
			filename: "inspect.json",
			collect: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, runtime, "inspect", containerName).Output()
			},
			redact: redactInspect,
		},
		{
			filename: "dmesg.txt",
			collect: func(ctx context.Context) ([]byte, error) {
				return exec.CommandContext(ctx, "dmesg").CombinedOutput()
			},
		},
	}
	writeDumpItems(dir, items)
	return dir
}

func writeDumpItems(dir string, items []dumpItem) {
	var wg sync.WaitGroup
	for _, item := range items {
		wg.Add(1)
		go func(it dumpItem) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), dumpCommandTimeout)
			defer cancel()
			data, err := it.collect(ctx)
			if err != nil {
				data = []byte(fmt.Sprintf("(collection failed: %v)\n", err))
			} else if it.redact != nil {
				if data, err = it.redact(data); err != nil {
					data = []byte(fmt.Sprintf("(not saved: the output could not be redacted: %v)\n", err))
				}
			}
			if len(data) > 0 {
				if writeErr := writePrivateFile(filepath.Join(dir, it.filename), data); writeErr != nil {
					log.Printf("reaper: writing dump %s: %v", it.filename, writeErr)
				}
			}
		}(item)
	}
	wg.Wait()
}

// makePrivateDir creates dir owner-only. It must not exist yet, so a name
// that is already taken (or a planted symlink) is never written into.
func makePrivateDir(dir string) error {
	if err := os.Mkdir(dir, dumpDirMode); err != nil {
		return err
	}
	// Mkdir is subject to the umask, which can only take bits away; Chmod
	// makes the mode exact.
	return os.Chmod(dir, dumpDirMode)
}

// writePrivateFile creates a new owner-only file. O_EXCL refuses an existing
// path, including a symlink, so nothing outside the dump is written.
func writePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, dumpFileMode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// protectDumps makes the dumps root and everything aw keeps in it
// owner-only, creating the root if needed. Symlinks are never followed: a
// symlinked root is an error, and symlinks inside it are left alone, so
// nothing outside the dumps directory is changed.
func protectDumps(root string) error {
	info, err := os.Lstat(root)
	switch {
	case os.IsNotExist(err):
		if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
			return err
		}
		return makePrivateDir(root)
	case err != nil:
		return err
	case !info.IsDir():
		// Lstat reports a symlink as a non-directory.
		return fmt.Errorf("%s is not a directory", root)
	}
	if err := os.Chmod(root, dumpDirMode); err != nil {
		return err
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() { // ReadDir does not follow symlinks
			continue
		}
		dir := filepath.Join(root, e.Name())
		if err := os.Chmod(dir, dumpDirMode); err != nil {
			log.Printf("reaper: protecting dump %s: %v", e.Name(), err)
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			log.Printf("reaper: protecting dump %s: %v", e.Name(), err)
			continue
		}
		for _, f := range files {
			if !f.Type().IsRegular() {
				continue
			}
			if err := os.Chmod(filepath.Join(dir, f.Name()), dumpFileMode); err != nil {
				log.Printf("reaper: protecting dump %s/%s: %v", e.Name(), f.Name(), err)
			}
		}
	}
	return nil
}

// redactInspect blanks the values of Config.Env and drops Config.CreateCommand
// (Podman records the full command line there, -e KEY=VALUE included) from
// `<runtime> inspect` output. Values can still appear elsewhere, such as in
// the command arguments or in labels, so a dump is not secret-free.
func redactInspect(data []byte) ([]byte, error) {
	var objs []map[string]any
	if err := json.Unmarshal(data, &objs); err != nil {
		return nil, errors.New("inspect output is not a JSON array of objects")
	}
	for _, obj := range objs {
		// A missing or null Config/Env has nothing to redact. Any other
		// unexpected shape is refused rather than saved as is; the error
		// never quotes the input.
		rawCfg, ok := obj["Config"]
		if !ok || rawCfg == nil {
			continue
		}
		cfg, ok := rawCfg.(map[string]any)
		if !ok {
			return nil, errors.New("unexpected Config type")
		}
		if rawEnv, ok := cfg["Env"]; ok && rawEnv != nil {
			env, ok := rawEnv.([]any)
			if !ok {
				return nil, errors.New("unexpected Config.Env type")
			}
			for i, kv := range env {
				s, ok := kv.(string)
				if !ok {
					return nil, errors.New("unexpected Config.Env entry")
				}
				if name, _, ok := strings.Cut(s, "="); ok {
					env[i] = name + "=<redacted>"
				} else {
					env[i] = "<redacted>"
				}
			}
		}
		if _, ok := cfg["CreateCommand"]; ok {
			cfg["CreateCommand"] = "<redacted>"
		}
	}
	return json.MarshalIndent(objs, "", "    ")
}

func ClearDumps() {
	dumpDir := DumpDir()
	entries, err := os.ReadDir(dumpDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			_ = os.RemoveAll(filepath.Join(dumpDir, e.Name()))
		}
	}
}

func ShowDump(dumpPath string) int {
	entries, err := os.ReadDir(dumpPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading dump directory: %v\n", err)
		return 1
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	for i, name := range files {
		if i > 0 {
			fmt.Println()
		}
		fmt.Printf("=== %s ===\n", name)
		data, err := os.ReadFile(filepath.Join(dumpPath, name))
		if err != nil {
			fmt.Fprintf(os.Stderr, "(read error: %v)\n", err)
			continue
		}
		content := strings.TrimRight(string(data), "\n")
		fmt.Println(content)
	}

	return 0
}
