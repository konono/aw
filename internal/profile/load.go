package profile

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/konono/aw/v4/internal/gitroot"
	"github.com/konono/aw/v4/internal/platform"
	"gopkg.in/yaml.v3"
)

var configFileNames = []string{".aw.yml", ".aw.yaml"}

const legacyConfigFileName = ".agent-workspace.yml"
var globalConfigFileNames = []string{"config.yml", "config.yaml"}

// globalConfigDir returns the directory for the global config file (~/.config/aw).
var globalConfigDir = func() (string, error) {
	return platform.ConfigDir(), nil
}

// Load finds and loads the config file.
// It merges configs in order: builtin → ~/.config/aw/config.yml → .aw.yml.
// Project config is looked up at the git repository root, or the current directory
// if not in a git repository. If no config file is found, it returns the built-in
// default config.
func Load() (*Config, error) {
	return loadInternal(false)
}

// LoadQuiet finds and loads the config file like Load, but skips the
// interactive trust prompt and deprecation warnings. Use this for
// non-interactive contexts like shell tab completion where only profile/team
// names are needed and stdin may not be a terminal.
//
// Security note: the returned Config may contain untrusted sensitive fields
// (mounts, env, worktree hooks, etc.) because the project trust gate is skipped.
// Callers must not use these fields to execute commands or modify the host.
// Current callers: completion predictors read map keys (names), and
// aw init dockerfile reads only whether a profile's image is set.
func LoadQuiet() (*Config, error) {
	return loadInternal(true)
}

func loadInternal(quiet bool) (*Config, error) {
	globalCfg, err := loadGlobalConfig(quiet)
	if err != nil {
		return nil, err
	}

	var dir string
	if repoRoot, err := gitroot.FindRoot(); err == nil {
		dir = repoRoot
	} else if cwd, err := os.Getwd(); err == nil {
		dir = cwd
	}

	var projectCfg, gatedCfg *Config
	var pending *pendingTrust
	var projectPath string
	if dir != "" {
		var deprecated bool
		projectPath, deprecated = findProjectConfig(dir)
		if projectPath != "" {
			if !quiet && deprecated {
				fmt.Fprintf(os.Stderr, "Warning: %s is deprecated, rename to .aw.yml\n", legacyConfigFileName)
			}
			data, err := os.ReadFile(projectPath)
			if err == nil {
				if quiet {
					projectCfg, err = parseQuiet(data)
				} else {
					projectCfg, err = Parse(data)
				}
				if err != nil {
					return nil, err
				}
				gatedCfg = projectCfg
				if !quiet {
					gatedCfg, pending, err = gateProjectConfig(projectPath, data, projectCfg)
					if err != nil {
						return nil, fmt.Errorf("checking project config trust: %w", err)
					}
				}
				resolveEnvFilePaths(projectCfg, filepath.Dir(projectPath))
				if gatedCfg != projectCfg {
					resolveEnvFilePaths(gatedCfg, filepath.Dir(projectPath))
				}
			} else if !os.IsNotExist(err) {
				return nil, fmt.Errorf("reading config file: %w", err)
			}
		}
	}

	return assembleConfig(globalCfg, projectCfg, gatedCfg, pending, projectPath), nil
}

// assembleConfig merges the loaded layers. When the project trust gate
// withheld settings (pending != nil), the result is built from gatedCfg and
// carries what ConfirmProjectTrust needs to apply projectCfg in full for an
// approved profile.
func assembleConfig(globalCfg, projectCfg, gatedCfg *Config, pending *pendingTrust, projectPath string) *Config {
	applied := mergeLoaded(globalCfg, gatedCfg, projectPath)
	if pending != nil {
		// Project defaults reach every profile, including ones the project
		// file does not mention, so give those a scope too.
		for name := range applied.Profiles {
			pending.addScope(name)
		}
		pending.full = mergeLoaded(globalCfg, projectCfg, projectPath).Profiles
		if len(pending.scopes) > 0 {
			applied.pendingTrust = pending
		}
	}
	return applied
}

// addScope records profileName's trust scope if the project config gives it
// anything sensitive.
func (pt *pendingTrust) addScope(profileName string) {
	if scope := trustScopeFor(pt.raw, profileName); len(scope.entries) > 0 {
		pt.scopes[profileName] = scope
	}
}

// mergeLoaded layers builtin → global → project and applies defaults.
func mergeLoaded(globalCfg, projectCfg *Config, projectPath string) *Config {
	merged := builtinConfig
	if globalCfg != nil {
		merged = MergeConfig(merged, *globalCfg)
	}
	if projectCfg != nil {
		merged = MergeConfig(merged, *projectCfg)
		merged.Source = ConfigSource{FilePath: projectPath}
	} else if globalCfg != nil {
		if d, err := globalConfigDir(); err == nil {
			merged.Source = ConfigSource{FilePath: findGlobalConfig(d)}
		}
	} else {
		merged.Source = ConfigSource{IsBuiltin: true}
	}

	applied := ApplyDefaults(merged)
	return &applied
}

// findGlobalConfig searches dir for a global config file (config.yml or config.yaml).
func findGlobalConfig(dir string) string {
	for _, name := range globalConfigFileNames {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func loadGlobalConfig(quiet bool) (*Config, error) {
	dir, err := globalConfigDir()
	if err != nil {
		return nil, nil
	}
	path := findGlobalConfig(dir)
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	var cfg *Config
	if quiet {
		cfg, err = parseQuiet(data)
	} else {
		cfg, err = Parse(data)
	}
	if err != nil {
		return nil, fmt.Errorf("parsing global config %s: %w", path, err)
	}
	resolveEnvFilePaths(cfg, dir)
	return cfg, nil
}

// LoadFile loads a config from the given file path.
// If the file does not exist, it returns the built-in default config.
func LoadFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			cfg := ApplyDefaults(builtinConfig)
			cfg.Source = ConfigSource{IsBuiltin: true}
			return &cfg, nil
		}
		return nil, fmt.Errorf("reading config file: %w", err)
	}

	userCfg, err := Parse(data)
	if err != nil {
		return nil, err
	}
	resolveEnvFilePaths(userCfg, filepath.Dir(path))

	merged := MergeConfig(builtinConfig, *userCfg)
	merged.Source = ConfigSource{FilePath: path}
	applied := ApplyDefaults(merged)
	return &applied, nil
}

// Parse parses YAML bytes into a Config.
func Parse(data []byte) (*Config, error) {
	cfg, hadLegacy, err := parseConfig(data)
	if err != nil {
		return nil, err
	}
	if hadLegacy {
		fmt.Fprintln(os.Stderr, "Warning: 'export:' config field is deprecated, use 'build:' instead.")
	}
	return cfg, nil
}

func parseQuiet(data []byte) (*Config, error) {
	cfg, _, err := parseConfig(data)
	return cfg, err
}

func parseConfig(data []byte) (cfg *Config, hadLegacyExport bool, err error) {
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, false, fmt.Errorf("parsing config: %w", err)
	}

	if c.Profiles == nil {
		c.Profiles = make(map[string]Profile)
	}

	hadLegacy := c.Defaults.AsProfile().hadLegacyExport
	if !hadLegacy {
		for _, p := range c.Profiles {
			if p.hadLegacyExport {
				hadLegacy = true
				break
			}
		}
	}

	return &c, hadLegacy, nil
}

// findProjectConfig searches dir for a project config file.
// It checks .aw.yml, .aw.yaml (in order), then falls back to the legacy
// .agent-workspace.yml. Returns the path and whether it matched the legacy name.
func findProjectConfig(dir string) (path string, deprecated bool) {
	for _, name := range configFileNames {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p, false
		}
	}
	p := filepath.Join(dir, legacyConfigFileName)
	if _, err := os.Stat(p); err == nil {
		return p, true
	}
	return "", false
}

// ProjectConfigPath returns the path for the project-local config file.
// If an existing project config is found, it returns that path.
// Otherwise it returns <git-root>/.aw.yml (or <cwd>/.aw.yml if not in a git repo).
func ProjectConfigPath() string {
	var dir string
	if repoRoot, err := gitroot.FindRoot(); err == nil {
		dir = repoRoot
	} else if cwd, err := os.Getwd(); err == nil {
		dir = cwd
	}
	if dir == "" {
		return ""
	}
	if path, _ := findProjectConfig(dir); path != "" {
		return path
	}
	return filepath.Join(dir, ".aw.yml")
}

// FindProfileSource returns the config file path where the given profile is
// defined. It checks project config first, then global config, following the
// same priority as Load(). Returns empty string if the profile only exists in
// the builtin config.
func FindProfileSource(profileName string) string {
	checkProfile := func(path string) bool {
		if data, err := os.ReadFile(path); err == nil {
			if cfg, err := Parse(data); err == nil {
				if _, ok := cfg.Profiles[profileName]; ok {
					return true
				}
			}
		}
		return false
	}

	var dir string
	if repoRoot, err := gitroot.FindRoot(); err == nil {
		dir = repoRoot
	} else if cwd, err := os.Getwd(); err == nil {
		dir = cwd
	}
	if dir != "" {
		if path, _ := findProjectConfig(dir); path != "" {
			if checkProfile(path) {
				return path
			}
		}
	}

	if cfgDir, err := globalConfigDir(); err == nil {
		if path := findGlobalConfig(cfgDir); path != "" {
			if checkProfile(path) {
				return path
			}
		}
	}

	return ""
}
