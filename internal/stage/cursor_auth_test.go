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

// Launching a cursor profile must not copy the host's Cursor auth into the
// stage, even when CURSOR_CONFIG_DIR points at a directory holding auth.json.
func TestSyncToolConfig_CursorDoesNotCopyHostAuth(t *testing.T) {
	home := t.TempDir()
	cursorDir := filepath.Join(home, ".config", "cursor")
	if err := os.MkdirAll(cursorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cursorDir, "auth.json"), []byte(`{"accessToken":"host"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CURSOR_CONFIG_DIR", cursorDir)

	s := &DockerStage{ConfigSyncer: config.NewSyncer()}
	ec := &pipeline.ExecutionContext{
		Profile: profile.Profile{
			Environment: profile.EnvironmentContainer,
			Launch:      profile.LaunchCursor,
		},
		HomeDir: home,
		WorkDir: t.TempDir(),
	}

	stageDir, _, err := s.syncToolConfig(ec, "cursor", containerenv.Default())
	if err != nil {
		t.Fatalf("syncToolConfig() error: %v", err)
	}
	if stageDir == "" {
		t.Fatal("syncToolConfig() returned an empty stage dir")
	}
	if _, err := os.Stat(filepath.Join(stageDir, "auth.json")); !os.IsNotExist(err) {
		t.Errorf("host auth.json was copied into the stage (stat err = %v)", err)
	}
}
