package image

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed embed/Dockerfile.overlay.tmpl
var dockerfileOverlayTmpl string

// OverlayOptions describes the profile settings that aw applies on top of an
// image built from a custom Dockerfile.
type OverlayOptions struct {
	// CACert is the PEM data registered as a trusted CA. Empty means none.
	CACert []byte
	// SessionLog installs pty-logger for kubernetes.session_log.
	SessionLog bool
	// User is the USER of the base image, restored at the end of the overlay.
	// Empty leaves the overlay running as root, matching a base without USER.
	User string
}

// RenderOverlayDockerfile renders the overlay Dockerfile that restores user
// as the final USER.
func RenderOverlayDockerfile(user string) ([]byte, error) {
	if strings.ContainsAny(user, " \t\r\n") {
		return nil, fmt.Errorf("base image user %q contains whitespace", user)
	}
	return renderTemplate("Dockerfile.overlay", dockerfileOverlayTmpl, struct{ User string }{user})
}

// PrepareOverlayContext writes the overlay Dockerfile and its inputs to a
// temporary build context. The base image and OS packages are passed as the
// AW_OVERLAY_BASE and AW_EXTRA_PACKAGES build args.
func PrepareOverlayContext(opts OverlayOptions) (dir string, cleanup func(), err error) {
	df, err := RenderOverlayDockerfile(opts.User)
	if err != nil {
		return "", nil, err
	}
	tmpDir, err := os.MkdirTemp("", "aw-overlay-*")
	if err != nil {
		return "", nil, fmt.Errorf("creating temp dir: %w", err)
	}
	cleanupFn := func() { _ = os.RemoveAll(tmpDir) }

	if err := os.WriteFile(filepath.Join(tmpDir, "Dockerfile"), df, 0644); err != nil {
		cleanupFn()
		return "", nil, fmt.Errorf("writing overlay Dockerfile: %w", err)
	}
	if len(opts.CACert) > 0 {
		if err := os.WriteFile(filepath.Join(tmpDir, "ca-cert.pem"), opts.CACert, 0644); err != nil {
			cleanupFn()
			return "", nil, fmt.Errorf("writing ca-cert.pem: %w", err)
		}
	}
	if opts.SessionLog {
		if err := writePtyLoggerBinaries(tmpDir); err != nil {
			cleanupFn()
			return "", nil, fmt.Errorf("building pty-logger: %w", err)
		}
	}
	return tmpDir, cleanupFn, nil
}
