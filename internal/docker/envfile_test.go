package docker

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const envSecret = "AW-ENVFILE-SECRET-MARKER"

func TestValidateRunEnv_Rejects(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"LF in value", map[string]string{"K": envSecret + "\nmore"}, "line break"},
		{"CR in value", map[string]string{"K": envSecret + "\r"}, "line break"},
		{"NUL in value", map[string]string{"K": envSecret + "\x00"}, "NUL"},
		{"invalid UTF-8 value", map[string]string{"K": envSecret + "\xff"}, "UTF-8"},
		{"empty key", map[string]string{"": envSecret}, "empty"},
		{"key with =", map[string]string{"A=B": envSecret}, "'='"},
		{"key with space", map[string]string{"A B": envSecret}, "whitespace"},
		{"key with leading space", map[string]string{" A": envSecret}, "whitespace"},
		{"key with newline", map[string]string{"A\nB": envSecret}, "whitespace"},
		{"key with tab", map[string]string{"A\tB": envSecret}, "whitespace"},
		{"key with control char", map[string]string{"A\x01B": envSecret}, "control"},
		{"key starting with #", map[string]string{"#A": envSecret}, "'#'"},
		{"invalid UTF-8 key", map[string]string{"A\xff": envSecret}, "UTF-8"},
		{"BOM-prefixed key", map[string]string{"\uFEFFAPI_KEY": envSecret}, "byte order mark"},
		{"BOM-only key", map[string]string{"\uFEFF": envSecret}, "byte order mark"},
		{"zero-width key char", map[string]string{"A\u200bB": envSecret}, "format character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRunEnv(tt.env)
			if !errors.Is(err, ErrEnvNotTransportable) {
				t.Fatalf("err = %v, want ErrEnvNotTransportable", err)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.want) {
				t.Errorf("error %q does not mention %q", msg, tt.want)
			}
			if strings.Contains(msg, envSecret) {
				t.Errorf("error leaks the value: %q", msg)
			}
			if strings.ContainsAny(msg, "\n\r\x00\x01") {
				t.Errorf("error contains raw control characters: %q", msg)
			}
		})
	}
}

func TestValidateRunEnv_Accepts(t *testing.T) {
	env := map[string]string{
		"QUOTED":    `"quoted"`,
		"SINGLE":    `'single'`,
		"BACKSLASH": `back\slash\n`,
		"HASH":      "#hash",
		"SPACES":    " lead and trail ",
		"EQUALS":    "a=b=c",
		"MULTIBYTE": "日本語",
		"EMPTY":     "",
		"lower_1":   "x",
	}
	if err := ValidateRunEnv(env); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRunEnv_EntryLimit(t *testing.T) {
	// KEY + "=" + VALUE + "\n" in UTF-8 bytes; "あ" is 3 bytes.
	const key = "K"
	overhead := len(key) + 2
	ascii := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name  string
		value string
		ok    bool
	}{
		{"limit-1", ascii(MaxEnvFileEntry - overhead - 1), true},
		{"limit", ascii(MaxEnvFileEntry - overhead), true},
		{"limit+1", ascii(MaxEnvFileEntry - overhead + 1), false},
		// MaxEnvFileEntry - overhead is not a multiple of 3: pad with ASCII.
		{"multibyte at limit", strings.Repeat("あ", (MaxEnvFileEntry-overhead)/3) + ascii((MaxEnvFileEntry-overhead)%3), true},
		{"multibyte over limit", strings.Repeat("あ", (MaxEnvFileEntry-overhead)/3+1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRunEnv(map[string]string{key: tt.value})
			if (err == nil) != tt.ok {
				t.Fatalf("len %d: err = %v, want ok %v", len(tt.value), err, tt.ok)
			}
			if err != nil && strings.Contains(err.Error(), tt.value[:16]) {
				t.Errorf("error leaks the value")
			}
		})
	}
}

func TestWriteEnvFile(t *testing.T) {
	env := map[string]string{
		"B":      `"quoted" back\slash`,
		"A":      "日本語 " + envSecret,
		"HASHED": "#x",
	}
	path, remove, err := writeEnvFile(env)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "A=日本語 " + envSecret + "\nB=\"quoted\" back\\slash\nHASHED=#x\n"
	if string(got) != want {
		t.Errorf("content = %q, want %q", got, want)
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Errorf("dir mode = %v, want 0700", perm)
		}
		fileInfo, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0o600 {
			t.Errorf("file mode = %v, want 0600", perm)
		}
	}

	remove()
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("directory still exists after remove: %v", err)
	}
	remove() // safe twice
}

func TestWriteEnvFile_EmptyWritesNothing(t *testing.T) {
	path, remove, err := writeEnvFile(nil)
	if err != nil || path != "" {
		t.Fatalf("got %q, %v; want no file", path, err)
	}
	remove()
}

func TestWriteEnvFile_InvalidWritesNothing(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	if _, _, err := writeEnvFile(map[string]string{"K": envSecret + "\n"}); err == nil {
		t.Fatal("expected an error")
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("temp dir has %d entries, want none", len(entries))
	}
}
