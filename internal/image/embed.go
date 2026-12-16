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

//go:embed embed/Dockerfile.tmpl
var dockerfileTmpl string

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

// osSpec is what differs between the OS templates: the base image and
// whether the distribution uses dnf (UBI) or apt.
type osSpec struct {
	BaseImage string
	DNF       bool
}

var osSpecs = map[profile.OSTemplate]osSpec{
	profile.OSDebian12:   {BaseImage: "debian:bookworm-slim"},
	profile.OSDebian13:   {BaseImage: "debian:trixie-slim"},
	profile.OSUBI9:       {BaseImage: "registry.access.redhat.com/ubi9/ubi:latest", DNF: true},
	profile.OSUBI10:      {BaseImage: "registry.access.redhat.com/ubi10/ubi:latest", DNF: true},
	profile.OSUbuntu2604: {BaseImage: "ubuntu:26.04"},
}

// dockerfileData is the template input: the container environment
// ({{.User}}, {{.Home}}, ...) plus the OS specifics.
type dockerfileData struct {
	containerenv.Config
	osSpec
}

func RenderDockerfile(os profile.OSTemplate, cenv containerenv.Config) ([]byte, error) {
	spec, ok := osSpecs[os]
	if !ok {
		return nil, fmt.Errorf("unknown OS template: %q", os)
	}
	return renderTemplate("Dockerfile", dockerfileTmpl, dockerfileData{Config: cenv, osSpec: spec})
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
	b, err := RenderDockerfile(profile.OSDebian13, containerenv.Default())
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
