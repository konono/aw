package manifest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/konono/aw/v4/internal/profile"
)

func cursorProfile() profile.Profile {
	return profile.Profile{
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchCursor,
	}
}

// Cursor's host auth must never be copied into a manifest: on macOS it lives
// in the Keychain, and reading another application's Keychain items is what
// credential-stealing malware does.
func TestAutoDetectSecrets_CursorIgnoresHostAuthFile(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "cursor")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"accessToken":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	sc := autoDetectSecrets(cursorProfile(), home)
	if sc == nil {
		return
	}
	for _, f := range sc.Files {
		if filepath.Base(f.MountPath) == "auth.json" {
			t.Fatalf("cursor auth file was auto-detected: %+v", f)
		}
	}
}

func TestAutoDetectSecrets_CursorAPIKey(t *testing.T) {
	t.Setenv("CURSOR_API_KEY", "test-key")

	sc := autoDetectSecrets(cursorProfile(), t.TempDir())
	if sc == nil {
		t.Fatal("autoDetectSecrets() = nil, want CURSOR_API_KEY in env")
		return
	}
	for _, e := range sc.Env {
		if e == "CURSOR_API_KEY" {
			return
		}
	}
	t.Fatalf("Env = %v, want CURSOR_API_KEY", sc.Env)
}

func TestAutoDetectSecrets_AntigravityEnvVars(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "test-gemini-key")
	t.Setenv("AGY_ADC_AUTH", "true")

	p := profile.Profile{
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchAntigravity,
	}
	sc := autoDetectSecrets(p, t.TempDir())
	if sc == nil {
		t.Fatal("autoDetectSecrets() = nil, want GEMINI_API_KEY and AGY_ADC_AUTH in env")
		return
	}
	found := map[string]bool{}
	for _, e := range sc.Env {
		found[e] = true
	}
	for _, want := range []string{"GEMINI_API_KEY", "AGY_ADC_AUTH"} {
		if !found[want] {
			t.Errorf("Env = %v, missing %s", sc.Env, want)
		}
	}
}

func TestAutoDetectSecrets_AntigravityIgnoresHostOAuthToken(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "antigravity-oauth-token"), []byte(`{"token":"host"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	p := profile.Profile{
		Environment: profile.EnvironmentContainer,
		Launch:      profile.LaunchAntigravity,
	}
	sc := autoDetectSecrets(p, home)
	if sc == nil {
		return
	}
	for _, f := range sc.Files {
		if filepath.Base(f.MountPath) == "antigravity-oauth-token" {
			t.Fatalf("antigravity host oauth token was auto-detected: %+v", f)
		}
	}
}

func TestAutoDetectSecrets_CodexAuthFile(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(src, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	p := profile.Profile{Environment: profile.EnvironmentContainer, Launch: profile.LaunchCodex}
	sc := autoDetectSecrets(p, home)
	if sc == nil {
		t.Fatal("autoDetectSecrets() = nil, want codex auth file")
		return
	}
	for _, f := range sc.Files {
		if f.Source == src {
			return
		}
	}
	t.Fatalf("Files = %+v, want source %s", sc.Files, src)
}
