package manifest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/konono/aw/v4/internal/config"
	"github.com/konono/aw/v4/internal/image"
	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/toolinfo"
)

func renderInitConfigMap(name, namespace string) (Resource, error) {
	initScript := string(image.InitScript())

	cm := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":      name + "-init",
			"namespace": namespace,
			"labels": map[string]string{
				labelManagedBy: "aw",
			},
		},
		"data": map[string]string{
			"aw-init.sh": initScript,
		},
	}

	data, err := yaml.Marshal(cm)
	if err != nil {
		return Resource{}, err
	}

	return Resource{Kind: "ConfigMap", Name: name + "-init", YAML: data}, nil
}

type configMapItem struct {
	Key  string
	Path string
}

func renderToolConfigMap(name, namespace, tool, homeDir string, p profile.Profile) (*Resource, []configMapItem, error) {
	if tool == "" {
		return nil, nil, nil
	}

	spec := toolSyncSpec(tool, p)
	if spec == nil {
		return nil, nil, nil
	}

	srcDir := toolinfo.HomePath(tool, homeDir)
	cmData, items := collectToolConfigData(srcDir, *spec, tool)
	if len(cmData) == 0 {
		return nil, nil, nil
	}

	cm := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":      name + "-tool-config",
			"namespace": namespace,
			"labels": map[string]string{
				labelManagedBy: "aw",
			},
		},
		"data": cmData,
	}

	data, err := yaml.Marshal(cm)
	if err != nil {
		return nil, nil, err
	}

	r := Resource{Kind: "ConfigMap", Name: name + "-tool-config", YAML: data}
	return &r, items, nil
}

func toolSyncSpec(tool string, p profile.Profile) *config.ToolSyncSpec {
	credStore, seedHost := p.CodexSyncOptions()
	// Only file-based credential storage works inside a K8s pod.
	if credStore != "" && credStore != "file" {
		credStore = "file"
	}
	// "always" would embed auth.json (with tokens) into a plaintext ConfigMap.
	if seedHost == "always" {
		seedHost = "if_missing"
	}
	return config.ToolSyncSpecFor(tool, credStore, seedHost)
}

func collectToolConfigData(srcDir string, spec config.ToolSyncSpec, tool string) (map[string]string, []configMapItem) {
	data := make(map[string]string)
	var items []configMapItem
	hasNested := false
	for _, f := range spec.Files {
		// Host hook scripts reference host paths that don't exist in the pod.
		if filepath.Base(f) == "hooks.json" {
			continue
		}
		path := filepath.Join(srcDir, f)
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if patcher, ok := spec.Patch[f]; ok {
			patched, err := patcher(content)
			if err == nil {
				content = patched
			}
		}
		if filepath.Base(f) == "settings.json" {
			content = stripHooksFromSettings(content)
		}
		slashPath := filepath.ToSlash(f)
		// Kubernetes ConfigMap keys cannot contain '/'; encode subpaths and
		// project them back to their nested path via volume items.
		key := strings.ReplaceAll(slashPath, "/", "--")
		if strings.Contains(slashPath, "/") {
			hasNested = true
		}
		data[key] = string(content)
		items = append(items, configMapItem{Key: key, Path: slashPath})
	}
	if !hasNested {
		return data, nil
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Path < items[j].Path
	})
	return data, items
}

// stripHooksFromSettings removes hooks from settings.json for K8s.
// Hook scripts reference host paths that don't exist in the pod.
func stripHooksFromSettings(data []byte) []byte {
	var settings map[string]interface{}
	if err := json.Unmarshal(data, &settings); err != nil {
		return data
	}
	delete(settings, "hooks")
	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return data
	}
	return append(out, '\n')
}
