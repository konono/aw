package manifest

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/konono/aw/v4/internal/containerenv"
	"github.com/konono/aw/v4/internal/pathutil"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/stage"
)

func renderEnvSecret(name, namespace string, sc *profile.SecretsConfig, p profile.Profile) (Resource, error) {
	envData := collectEnvSecrets(sc, p)

	secret := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]interface{}{
			"name":      name + "-env-secrets",
			"namespace": namespace,
			"labels": map[string]string{
				labelManagedBy: "aw",
			},
		},
		"type": "Opaque",
	}

	if len(envData) > 0 {
		secret["stringData"] = envData
	} else {
		secret["stringData"] = map[string]string{}
	}

	data, err := yaml.Marshal(secret)
	if err != nil {
		return Resource{}, err
	}
	return Resource{Kind: "Secret", Name: name + "-env-secrets", YAML: data}, nil
}

// renderFileSecretFromData renders a file Secret from pre-collected data.
func renderFileSecretFromData(name, namespace string, fileData map[string]string) (*Resource, error) {
	if len(fileData) == 0 {
		return nil, nil
	}

	secret := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]interface{}{
			"name":      name + "-file-secrets",
			"namespace": namespace,
			"labels": map[string]string{
				labelManagedBy: "aw",
			},
		},
		"type": "Opaque",
	}

	bd := make(map[string]string, len(fileData))
	for k, v := range fileData {
		bd[k] = base64.StdEncoding.EncodeToString([]byte(v))
	}
	secret["data"] = bd

	data, err := yaml.Marshal(secret)
	if err != nil {
		return nil, err
	}
	r := Resource{Kind: "Secret", Name: name + "-file-secrets", YAML: data}
	return &r, nil
}

// effectiveSecretsForDeployment returns a SecretsConfig that only includes
// files that were actually collected, so the Deployment doesn't reference
// mounts/envs for files that couldn't be read.
func effectiveSecretsForDeployment(sc *profile.SecretsConfig, collectedData map[string]string) *profile.SecretsConfig {
	if sc == nil {
		return nil
	}
	var files []profile.SecretFile
	for _, f := range sc.Files {
		key := secretKeyForFile(f)
		if _, ok := collectedData[key]; ok {
			files = append(files, f)
		}
	}
	if len(sc.Env) == 0 && len(files) == 0 {
		return nil
	}
	return &profile.SecretsConfig{
		Env:   sc.Env,
		Files: files,
	}
}

func collectEnvSecrets(sc *profile.SecretsConfig, p profile.Profile) map[string]string {
	var result map[string]string

	if p.EffectiveGhToken() {
		if token := detectGhToken(); token != "" {
			if result == nil {
				result = make(map[string]string)
			}
			result["GITHUB_TOKEN"] = token
		}
	}

	if sc != nil {
		for _, entry := range sc.Env {
			key, val, hasValue := strings.Cut(entry, "=")
			if !hasValue {
				val = os.Getenv(key)
			}
			if val != "" {
				if result == nil {
					result = make(map[string]string)
				}
				result[key] = val
			} else {
				fmt.Fprintf(os.Stderr, "Warning: secrets.env: %s is not set\n", key)
			}
		}
	}

	return result
}

func collectFileSecrets(sc *profile.SecretsConfig, homeDir string) map[string]string {
	if sc == nil || len(sc.Files) == 0 {
		return nil
	}

	result := make(map[string]string)
	for _, f := range sc.Files {
		key := secretKeyForFile(f)
		src := pathutil.ExpandTilde(f.Source, homeDir)
		data, err := os.ReadFile(src)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: secrets.files: %s: %v\n", f.Source, err)
			continue
		}
		result[key] = string(data)
	}

	if len(result) == 0 {
		return nil
	}
	return result
}

var safeKeyRe = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

// secretKeyForFile generates a unique Secret data key from a SecretFile.
// Derives the key from mountPath (guaranteed unique per volume mount) to
// avoid collisions between files with the same parent-dir/filename.
func secretKeyForFile(f profile.SecretFile) string {
	key := strings.TrimPrefix(f.MountPath, "/")
	key = safeKeyRe.ReplaceAllString(key, "-")
	if len(key) > 253 {
		key = key[:253]
	}
	return key
}

func detectGhToken() string {
	token, err := stage.DetectGhToken()
	if err != nil {
		return ""
	}
	return token
}

// secretFileVolumeMounts returns volume mounts for files in the file Secret.
func secretFileVolumeMounts(sc *profile.SecretsConfig) []volumeMount {
	if sc == nil {
		return nil
	}
	var mounts []volumeMount
	for _, f := range sc.Files {
		mounts = append(mounts, volumeMount{
			name:      "secret-files",
			mountPath: f.MountPath,
			subPath:   secretKeyForFile(f),
			readOnly:  true,
		})
	}
	return mounts
}

// secretFileEnvVars returns env vars that point to mounted secret files.
func secretFileEnvVars(sc *profile.SecretsConfig) []map[string]string {
	if sc == nil {
		return nil
	}
	var envs []map[string]string
	for _, f := range sc.Files {
		if f.Env != "" {
			envs = append(envs, map[string]string{
				"name":  f.Env,
				"value": f.MountPath,
			})
		}
	}
	return envs
}

type volumeMount struct {
	name      string
	mountPath string
	subPath   string
	readOnly  bool
}

// detectToolAuthFile returns the host auth file to mount for the given tool,
// or "" if none is found. Only codex has a file-based auth store that aw
// picks up automatically. Cursor stores its tokens in the macOS Keychain;
// aw never reads another application's Keychain items, so Cursor needs
// CURSOR_API_KEY or an explicit kubernetes.secrets entry.
func detectToolAuthFile(tool, homeDir string) string {
	if tool == "codex" {
		path := filepath.Join(homeDir, ".codex", "auth.json")
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// HasSecretFiles returns true if the secrets config has files to mount.
func HasSecretFiles(sc *profile.SecretsConfig) bool {
	return sc != nil && len(sc.Files) > 0
}

// effectiveSecretsConfig returns the secrets config. Falls back to
// auto-detection when no explicit config is provided.
func effectiveSecretsConfig(p profile.Profile, homeDir string) *profile.SecretsConfig {
	if p.Kubernetes != nil && p.Kubernetes.Secrets != nil {
		return p.Kubernetes.Secrets
	}
	return autoDetectSecrets(p, homeDir)
}

func knownEnvVarsForTool(tool string) []string {
	switch tool {
	case "claude":
		return []string{
			"ANTHROPIC_API_KEY",
			"CLAUDE_CODE_USE_VERTEX", "ANTHROPIC_VERTEX_PROJECT_ID",
			"CLOUD_ML_PROJECT_ID", "GCP_PROJECT_ID",
			"ANTHROPIC_VERTEX_REGION", "CLOUD_ML_REGION", "GCP_REGION",
			"AWS_REGION", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
			"AWS_SESSION_TOKEN", "ANTHROPIC_BEDROCK_MODEL_ID",
		}
	case "codex":
		return []string{"OPENAI_API_KEY", "OPENAI_ORG_ID"}
	case "cursor":
		return []string{"CURSOR_API_KEY"}
	case "antigravity":
		return []string{"GEMINI_API_KEY", "GOOGLE_GEMINI_BASE_URL", "AGY_ADC_AUTH"}
	case "opencode":
		return []string{
			"ANTHROPIC_API_KEY",
			"OPENAI_API_KEY", "OPENAI_ORG_ID",
			"GEMINI_API_KEY", "GOOGLE_GEMINI_BASE_URL",
			"AWS_REGION", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
			"AWS_SESSION_TOKEN",
			"GCP_PROJECT_ID", "GCP_REGION",
		}
	default:
		return nil
	}
}

func autoDetectSecrets(p profile.Profile, homeDir string) *profile.SecretsConfig {
	var envVars []string
	var files []profile.SecretFile

	tool := p.EffectiveTool()
	for _, v := range knownEnvVarsForTool(tool) {
		if os.Getenv(v) != "" {
			envVars = append(envVars, v)
		}
	}

	adcPath := filepath.Join(homeDir, ".config", "gcloud", "application_default_credentials.json")
	if _, err := os.Stat(adcPath); err == nil {
		files = append(files, profile.SecretFile{
			Source:    adcPath,
			MountPath: "/run/secrets/aw/gcloud/application_default_credentials.json",
			Env:       "GOOGLE_APPLICATION_CREDENTIALS",
		})
	}

	cenv := containerenv.FromUser(p.EffectiveContainerUser())
	if path := detectToolAuthFile(tool, homeDir); path != "" {
		files = append(files, profile.SecretFile{
			Source:    path,
			MountPath: cenv.ToolDir(tool) + "/auth.json",
		})
	}

	if len(envVars) == 0 && len(files) == 0 {
		return nil
	}
	return &profile.SecretsConfig{Env: envVars, Files: files}
}
