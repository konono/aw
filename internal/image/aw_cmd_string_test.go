package image

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// awCmdStringFunc pulls the aw_cmd_string definition out of the real
// aw-init.sh. Sourcing the whole script would write files under $AW_HOME, so
// only the function under test is evaluated.
func awCmdStringFunc(t *testing.T) string {
	t.Helper()
	re := regexp.MustCompile(`(?ms)^aw_cmd_string\(\) \{\n.*?^\}\n`)
	fn := re.FindString(string(InitScript()))
	if fn == "" {
		t.Fatal("aw_cmd_string() not found in aw-init.sh")
	}
	return fn
}

// runAwCmdString builds the command line from args the way aw_exec does and
// runs it with `bash -c`, returning the argv the command actually received
// (one per line).
func runAwCmdString(t *testing.T, args ...string) []string {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	// The arguments are written into a script file rather than passed on
	// the command line: on Windows, bash.exe's command-line parsing mangles
	// quotes and newlines before aw_cmd_string ever sees them. In the
	// container (Linux) the arguments arrive as argv unchanged.
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	script := awCmdStringFunc(t) + `
set -- ` + strings.Join(quoted, " ") + `
cmd=$(aw_cmd_string "$@")
bash -c "show() { for a in \"\$@\"; do printf '<%s>\n' \"\$a\"; done; }; $cmd"
`
	scriptPath := filepath.Join(t.TempDir(), "run.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", scriptPath).CombinedOutput()
	if err != nil {
		t.Fatalf("bash failed: %v\n%s", err, out)
	}
	s := strings.TrimRight(string(out), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func TestAwCmdString_PreservesArgumentsWithSpaces(t *testing.T) {
	got := runAwCmdString(t, "show", "-p", "two words", "")
	want := []string{"<-p>", "<two words>", "<>"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAwCmdString_PreservesShellMetacharacters(t *testing.T) {
	got := runAwCmdString(t, "show", "a && b", "$HOME", "it's", `"q"`, "x\ny", "*")
	want := []string{"<a && b>", "<$HOME>", "<it's>", `<"q">`, "<x", "y>", "<*>"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAwCmdString_SingleArgumentIsAShellString(t *testing.T) {
	// `aw p -- "show a && show b"` and the legacy `-c "..."` hand the shell
	// one string to interpret; that must keep working.
	got := runAwCmdString(t, "show a && show 'b c'")
	want := []string{"<a>", "<b c>"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAwExec_UsesAwCmdString(t *testing.T) {
	re := regexp.MustCompile(`(?ms)^aw_exec\(\) \{\n.*?^\}\n`)
	fn := re.FindString(string(InitScript()))
	if fn == "" {
		t.Fatal("aw_exec() not found in aw-init.sh")
	}
	if !strings.Contains(fn, `aw_cmd_string "$@"`) {
		t.Error(`aw_exec should build its command with aw_cmd_string "$@"`)
	}
	if strings.Contains(fn, `"$*"`) || strings.Contains(fn, `\"$*\"`) {
		t.Error(`aw_exec must not join arguments with "$*" (it re-splits them on spaces)`)
	}
}

// TestAwExec_SessionLogPreservesArguments runs aw_exec with AW_SESSION_LOG=1,
// which hands the command to util-linux script(1) through AW_EXEC_CMD, and
// checks the command receives the same argv as on the normal path.
func TestAwExec_SessionLogPreservesArguments(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	scriptBin, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script not available")
	}
	// The container's script(1) is util-linux; BSD/macOS script has no -c.
	if out, err := exec.Command(scriptBin, "--version").CombinedOutput(); err != nil || !strings.Contains(string(out), "util-linux") {
		t.Skip("needs util-linux script(1)")
	}

	re := regexp.MustCompile(`(?ms)^aw_exec\(\) \{\n.*?^\}\n`)
	awExec := re.FindString(string(InitScript()))
	if awExec == "" {
		t.Fatal("aw_exec() not found in aw-init.sh")
	}

	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(dir, "argv")
	// show records its argv; pty-logger is a stand-in that exits at once.
	for name, body := range map[string]string{
		"show":       "#!/bin/sh\nfor a in \"$@\"; do printf '<%s>\\n' \"$a\"; done > \"$AW_TEST_OUT\"\n",
		"pty-logger": "#!/bin/sh\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(dir, "env.sh")
	if err := os.WriteFile(envFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// show is given by full path: bash -l reads /etc/profile, which may
	// reset PATH.
	args := []string{filepath.Join(binDir, "show"), "-p", "two words", "", "it's", `"q"`, "x\ny", "$HOME", "*"}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	runner := "aw_log() { :; }\n" + awCmdStringFunc(t) + awExec +
		"aw_exec " + strings.Join(quoted, " ") + "\n"
	runnerPath := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", runnerPath)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + binDir + ":/usr/bin:/bin",
		"AW_SESSION_LOG=1",
		"AW_HOME=" + filepath.Join(dir, "home"),
		"AW_ENV_FILE=" + envFile,
		"AW_TEST_OUT=" + outFile,
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("aw_exec failed: %v\n%s", err, out)
	}
	b, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("the command did not run: %v", err)
	}
	got := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	want := []string{"<-p>", "<two words>", "<>", "<it's>", `<"q">`, "<x", "y>", "<$HOME>", "<*>"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
