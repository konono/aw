package image

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"text/template"

	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/profile"
)

func sanitizeLF(b []byte) []byte {
	return bytes.ReplaceAll(b, []byte("\r"), nil)
}

//go:embed embed/Dockerfile.debian12.tmpl
var dockerfileDebian12Tmpl string

//go:embed embed/Dockerfile.ubi9.tmpl
var dockerfileUBI9Tmpl string

//go:embed embed/Dockerfile.ubi10.tmpl
var dockerfileUBI10Tmpl string

//go:embed embed/Dockerfile.debian13.tmpl
var dockerfileDebian13Tmpl string

//go:embed embed/Dockerfile.ubuntu2604.tmpl
var dockerfileUbuntu2604Tmpl string

//go:embed embed/entrypoint.sh
var entrypointSh []byte

//go:embed embed/aw-init.sh
var awInitSh []byte

//go:embed embed/aw-deps.sh
var awDepsSh []byte

//go:embed all:embed/pty-logger
var ptyLoggerFS embed.FS

//go:embed all:embed/sockrelay
var sockRelayFS embed.FS

var dockerfileTmpls = map[profile.OSTemplate]string{
	profile.OSDebian12:   dockerfileDebian12Tmpl,
	profile.OSDebian13:   dockerfileDebian13Tmpl,
	profile.OSUBI9:       dockerfileUBI9Tmpl,
	profile.OSUBI10:      dockerfileUBI10Tmpl,
	profile.OSUbuntu2604: dockerfileUbuntu2604Tmpl,
}

func RenderDockerfile(os profile.OSTemplate, cenv containerenv.Config) ([]byte, error) {
	tmplStr, ok := dockerfileTmpls[os]
	if !ok {
		return nil, fmt.Errorf("unknown OS template: %q", os)
	}
	return renderTemplate("Dockerfile", tmplStr, cenv)
}

// Entrypoint returns the static entrypoint script.
func Entrypoint() []byte {
	return sanitizeLF(entrypointSh)
}

// InitScript returns the embedded aw-init.sh content.
func InitScript() []byte {
	return sanitizeLF(awInitSh)
}

// DepsScript returns the embedded aw-deps.sh content.
func DepsScript() []byte {
	return sanitizeLF(awDepsSh)
}

func DefaultDockerfile() []byte {
	b, err := RenderDockerfile(profile.OSDebian12, containerenv.Default())
	if err != nil {
		panic(fmt.Sprintf("rendering default Dockerfile: %v", err))
	}
	return b
}

// PtyLoggerFS returns the embedded pty-logger source tree for session logging.
func PtyLoggerFS() fs.FS {
	sub, err := fs.Sub(ptyLoggerFS, "embed/pty-logger")
	if err != nil {
		panic(fmt.Sprintf("embedded pty-logger source not found: %v", err))
	}
	return sub
}

// SockRelayFS returns the embedded sockrelay source tree.
func SockRelayFS() fs.FS {
	sub, err := fs.Sub(sockRelayFS, "embed/sockrelay")
	if err != nil {
		panic(fmt.Sprintf("embedded sockrelay source not found: %v", err))
	}
	return sub
}

func renderTemplate(name, tmplStr string, data interface{}) ([]byte, error) {
	t, err := template.New(name).Parse(tmplStr)
	if err != nil {
		return nil, fmt.Errorf("parsing %s template: %w", name, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("rendering %s template: %w", name, err)
	}
	return sanitizeLF(buf.Bytes()), nil
}
