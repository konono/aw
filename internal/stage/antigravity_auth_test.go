package stage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/konono/aw/v4/internal/config"
	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/profile"
)

// Launching an antigravity profile must not copy the host's Antigravity OAuth
// token into the stage; container login stays isolated in the stage dir.
func TestSyncToolConfig_AntigravityDoesNotCopyHostAuth(t *testing.T) {
	home := t.TempDir()
	geminiDir := filepath.Join(home, ".gemini")
	agyDir := filepath.Join(geminiDir, "antigravity-cli")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(geminiDir, "antigravity-unified-session"), []byte(`{"token":"host"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyDir, "antigravity-oauth-token"), []byte(`{"token":"host"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyDir, "settings.json"), []byte(`{"colorScheme":"dark"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	s := &DockerStage{ConfigSyncer: config.NewSyncer()}
	ec := &pipeline.ExecutionContext{
		Profile: profile.Profile{
			Environment: profile.EnvironmentContainer,
			Launch:      profile.LaunchAntigravity,
		},
		HomeDir: home,
		WorkDir: t.TempDir(),
	}

	stageDir, containerDir, err := s.syncToolConfig(ec, "antigravity", containerenv.Default())
	if err != nil {
		t.Fatalf("syncToolConfig() error: %v", err)
	}
	if stageDir == "" {
		t.Fatal("syncToolConfig() returned an empty stage dir")
	}
	if containerDir != "/home/agent/.gemini" {
		t.Errorf("containerDir = %q, want /home/agent/.gemini", containerDir)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "antigravity-unified-session")); !os.IsNotExist(err) {
		t.Errorf("host antigravity-unified-session was copied into the stage (stat err = %v)", err)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "antigravity-cli", "antigravity-oauth-token")); !os.IsNotExist(err) {
		t.Errorf("host antigravity-oauth-token was copied into the stage (stat err = %v)", err)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "antigravity-cli", "settings.json")); err != nil {
		t.Errorf("antigravity-cli/settings.json should be synced into stage: %v", err)
	}
}
