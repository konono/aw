package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/konono/aw/v4/internal/recallshim"
	"github.com/konono/aw/v4/internal/version"
)

// recallInstallURL is where claude-recall can be installed from.
const recallInstallURL = "https://github.com/babarot/claude-recall"

// RecallCmd runs claude-recall so that resuming a session runs it in an aw
// container. Every argument goes to recall unchanged.
type RecallCmd struct {
	Args []string `arg:"" optional:"" help:"Arguments for recall."`
}

// recallEnv is what RecallCmd needs from its surroundings, so tests can
// replace it.
type recallEnv struct {
	goos     string
	home     string
	getenv   func(string) string
	lookPath func(string) (string, error)
	awPath   func() (string, error)
	exec     func(argv0 string, argv, envv []string) error
	environ  func() []string
	stderr   io.Writer
}

func defaultRecallEnv() (recallEnv, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return recallEnv{}, err
	}
	return recallEnv{
		goos:     runtime.GOOS,
		home:     home,
		getenv:   os.Getenv,
		lookPath: exec.LookPath,
		awPath:   stableAwPath,
		exec:     syscall.Exec,
		environ:  os.Environ,
		stderr:   os.Stderr,
	}, nil
}

func (c *RecallCmd) Run() error {
	env, err := defaultRecallEnv()
	if err != nil {
		return err
	}
	return runRecall(env, c.Args)
}

// runRecall finds recall, brings the claude shim up to date, and replaces
// this process with recall, the shim directory first on its PATH.
func runRecall(env recallEnv, args []string) error {
	if env.goos == "windows" {
		return errors.New("aw recall is not supported on Windows: the claude shim is a POSIX shell script")
	}

	recallBin, err := findRecall(env)
	if err != nil {
		return err
	}

	awPath, err := env.awPath()
	if err != nil {
		return err
	}
	dir := recallshim.DefaultDir(env.home)
	result, shimAw, err := recallshim.Ensure(dir, awPath, version.Version)
	if err != nil {
		return fmt.Errorf("preparing the claude shim: %w", err)
	}
	switch result {
	case recallshim.Written:
		_, _ = fmt.Fprintf(env.stderr, "aw: wrote the claude shim in %s (runs %s)\n", dir, awPath)
	case recallshim.KeptOther:
		_, _ = fmt.Fprintf(env.stderr, "aw: note: the claude shim runs %s, not this aw (%s); run `aw recall-shim install` to switch\n", shimAw, awPath)
	}

	if _, err := realClaude(env, dir); err != nil {
		switch env.getenv("AW_RECALL_MODE") {
		case "host":
			// Every resume goes to the host's claude, so none will work.
			_, _ = fmt.Fprintln(env.stderr, "aw: warning: AW_RECALL_MODE=host but no claude on PATH; resuming a session will fail")
		case "auto":
			_, _ = fmt.Fprintln(env.stderr, "aw: note: no claude on PATH; sessions in folders without an aw config cannot be resumed, and recall cannot start claude on the host")
		default:
			// Resuming in aw still works; recall's other ways of starting
			// claude on the host do not.
			_, _ = fmt.Fprintln(env.stderr, "aw: note: no claude on PATH; sessions resume in aw, but recall cannot start claude on the host")
		}
	}

	environ := setEnv(env.environ(), "PATH", recallshim.PrependPath(dir, env.getenv("PATH")))
	argv := append([]string{recallBin}, args...)
	if err := env.exec(recallBin, argv, environ); err != nil {
		return fmt.Errorf("running %s: %w", recallBin, err)
	}
	return nil
}

// findRecall locates the recall binary: AW_RECALL_BIN if set, else `recall`
// on PATH.
func findRecall(env recallEnv) (string, error) {
	if bin := env.getenv("AW_RECALL_BIN"); bin != "" {
		path, err := env.lookPath(bin)
		if err != nil {
			_, _ = fmt.Fprintf(env.stderr, "Error: AW_RECALL_BIN=%s: %v\n"+
				"Point it at the recall binary, or unset it to use `recall` from PATH (%s).\n", bin, err, recallInstallURL)
			return "", ExitError{Code: 127}
		}
		return absPath(path)
	}
	path, err := env.lookPath("recall")
	if err != nil {
		_, _ = fmt.Fprintf(env.stderr, "Error: claude-recall (`recall`) is not installed or not on PATH.\n"+
			"Install it from %s, or set AW_RECALL_BIN to its path.\n", recallInstallURL)
		return "", ExitError{Code: 127}
	}
	return absPath(path)
}

// realClaude returns the first claude on PATH outside the shim directory.
func realClaude(env recallEnv, shimDir string) (string, error) {
	for _, d := range filepath.SplitList(env.getenv("PATH")) {
		if d == "" || filepath.Clean(d) == filepath.Clean(shimDir) {
			continue
		}
		p := filepath.Join(d, recallshim.FileName)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
			if sameFile(p, filepath.Join(shimDir, recallshim.FileName)) {
				continue
			}
			return p, nil
		}
	}
	return "", errors.New("no claude on PATH")
}

func absPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return abs, nil
}

// setEnv returns environ with key set to value, replacing any earlier
// setting.
func setEnv(environ []string, key, value string) []string {
	out := make([]string, 0, len(environ)+1)
	prefix := key + "="
	for _, kv := range environ {
		if len(kv) >= len(prefix) && kv[:len(prefix)] == prefix {
			continue
		}
		out = append(out, kv)
	}
	return append(out, prefix+value)
}
