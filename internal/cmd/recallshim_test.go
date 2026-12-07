package cmd

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestShellQuoteForAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the alias is for POSIX shells")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	tests := map[string]string{
		filepath.Join(home, ".local", "share", "aw", "recall-shim"): `"$HOME/.local/share/aw/recall-shim"`,
		filepath.Join(home, "a"):                                   `"$HOME/a"`,
		"/opt/aw shim":                                             `"/opt/aw shim"`,
		home:                                                       `"` + home + `"`,
	}
	for dir, want := range tests {
		if got := shellQuoteForAlias(dir); got != want {
			t.Errorf("shellQuoteForAlias(%q) = %s, want %s", dir, got, want)
		}
	}
}
