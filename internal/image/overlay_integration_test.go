//go:build integration

package image

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testCACert returns a self-signed CA certificate in PEM form and the second
// line of its base64 body, which identifies it in a CA bundle.
func testCACert(t *testing.T) (pemData []byte, marker string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "aw overlay test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pemData = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return pemData, strings.Split(string(pemData), "\n")[2]
}

// TestIntegration_Overlay builds a minimal custom base image per package
// manager, applies the overlay with ca_cert and packages, and checks the CA
// is trusted, the package is installed and the base USER is restored.
//
//	go test -v -tags integration -timeout 20m ./internal/image/ -run TestIntegration_Overlay
func TestIntegration_Overlay(t *testing.T) {
	runtime := detectRuntime()
	bases := map[string]string{
		"apt": "FROM debian:trixie-slim\n" +
			"RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*\n" +
			"RUN useradd -m -u 1001 -g 0 agent\n" +
			"USER agent\n",
		"dnf": "FROM registry.access.redhat.com/ubi9/ubi\n" +
			"RUN useradd -m -u 1001 -g 0 agent\n" +
			"USER agent\n",
	}
	for name, baseDF := range bases {
		t.Run(name, func(t *testing.T) {
			baseDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(baseDir, "Dockerfile"), []byte(baseDF), 0644); err != nil {
				t.Fatal(err)
			}
			baseImage := "aw-overlay-test-base:" + name
			buildImage(t, runtime, baseImage, baseDir, nil)
			defer removeImage(runtime, baseImage)

			cert, marker := testCACert(t)
			overlayDir, cleanup, err := PrepareOverlayContext(OverlayOptions{CACert: cert, User: "agent"})
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			overlayImage := "aw-overlay-test:" + name
			buildImage(t, runtime, overlayImage, overlayDir, map[string]string{
				"AW_OVERLAY_BASE":   baseImage,
				"AW_EXTRA_PACKAGES": "jq",
			})
			defer removeImage(runtime, overlayImage)

			out := runContainerCommand(t, runtime, overlayImage, "sh", "-c",
				"id -un; command -v jq; cat /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt 2>/dev/null | grep -c -F '"+marker+"'")
			lines := strings.Fields(out)
			if len(lines) != 3 {
				t.Fatalf("unexpected output:\n%s", out)
			}
			if lines[0] != "agent" {
				t.Errorf("user = %q, want agent (base USER restored)", lines[0])
			}
			if !strings.HasSuffix(lines[1], "/jq") {
				t.Errorf("jq not installed: %q", lines[1])
			}
			if lines[2] == "0" {
				t.Error("CA certificate not found in the system bundle")
			}
		})
	}
}

// TestIntegration_OverlaySessionLog applies kubernetes.session_log on top of a
// custom base image and checks that pty-logger is installed and executable.
//
//	go test -v -tags integration -timeout 20m ./internal/image/ -run TestIntegration_OverlaySessionLog
func TestIntegration_OverlaySessionLog(t *testing.T) {
	runtime := detectRuntime()
	baseDir := t.TempDir()
	baseDF := "FROM debian:trixie-slim\n" +
		"RUN useradd -m -u 1001 -g 0 agent\n" +
		"USER agent\n"
	if err := os.WriteFile(filepath.Join(baseDir, "Dockerfile"), []byte(baseDF), 0644); err != nil {
		t.Fatal(err)
	}
	baseImage := "aw-overlay-test-base:sessionlog"
	buildImage(t, runtime, baseImage, baseDir, nil)
	defer removeImage(runtime, baseImage)

	overlayDir, cleanup, err := PrepareOverlayContext(OverlayOptions{SessionLog: true, User: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	overlayImage := "aw-overlay-test:sessionlog"
	buildImage(t, runtime, overlayImage, overlayDir, map[string]string{"AW_OVERLAY_BASE": baseImage})
	defer removeImage(runtime, overlayImage)

	out := runContainerCommand(t, runtime, overlayImage, "sh", "-c",
		"p=$(command -v pty-logger) && test -x \"$p\" && echo \"OK $p\"")
	if !strings.Contains(out, "OK /usr/local/bin/pty-logger") {
		t.Errorf("pty-logger not installed as an executable:\n%s", out)
	}
}
