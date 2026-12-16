package image

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/profile"
)

var updateGolden = flag.Bool("update", false, "rewrite the Dockerfile golden files")

// The rendered Dockerfiles are pinned byte for byte: the local image name is
// a hash of this content, so any change rebuilds every user's image.
func TestRenderDockerfile_Golden(t *testing.T) {
	for _, osTemplate := range []profile.OSTemplate{
		profile.OSDebian12, profile.OSDebian13, profile.OSUbuntu2604, profile.OSUBI9, profile.OSUBI10,
	} {
		for _, user := range []string{"", "dev"} {
			for _, sessionLog := range []bool{false, true} {
				for _, sockRelay := range []bool{false, true} {
					cenv := containerenv.FromUser(user)
					cenv.SessionLog = sessionLog
					cenv.SockRelay = sockRelay
					name := fmt.Sprintf("%s-user=%s-sessionlog=%t-sockrelay=%t", osTemplate, cenv.User, sessionLog, sockRelay)
					t.Run(name, func(t *testing.T) {
						got, err := RenderDockerfile(osTemplate, cenv)
						if err != nil {
							t.Fatal(err)
						}
						assertGolden(t, filepath.Join("testdata", "dockerfile", name+".golden"), got)
					})
				}
			}
		}
	}
}

func assertGolden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/image/ -run Golden -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the rendered Dockerfile", path)
	}
}

func TestOSSpecs_CoverAllOSTemplates(t *testing.T) {
	names := profile.OSTemplateNames()
	if len(names) != len(osSpecs) {
		t.Errorf("osSpecs has %d entries, OSTemplateNames %d", len(osSpecs), len(names))
	}
	for _, name := range names {
		if _, ok := osSpecs[profile.OSTemplate(name)]; !ok {
			t.Errorf("no osSpec for %q", name)
		}
	}
}
