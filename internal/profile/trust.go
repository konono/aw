package profile

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func isTrustEnvSet() bool {
	v := strings.ToLower(os.Getenv("AW_TRUST_PROJECT"))
	return v == "1" || v == "true" || v == "yes"
}

// sensitiveFieldDescriptions maps field names to human-readable risk descriptions
// displayed in the trust prompt.
var sensitiveFieldDescriptions = map[string]string{
	"worktree.on-create":    "execute shell commands on your HOST machine",
	"worktree.on-end":       "execute shell commands on your HOST machine",
	"mounts":                "expose host directories to the container",
	"dockerfile":            "use a custom Dockerfile for the container image",
	"image":                 "use a pre-built container image",
	"env":                   "set environment variables inside the container",
	"env_file":              "load environment variables from host files into the container",
	"packages":              "install OS packages inside the container",
	"mount_zellij":          "forward the host zellij session socket into the container",
	"share_claude_projects": "share this project's Claude Code transcripts from the host with the container",
}

// sensitiveFieldOrder is the order in which the trust prompt explains the
// settings it lists.
var sensitiveFieldOrder = []string{
	"worktree.on-create", "worktree.on-end", "mounts", "packages", "dockerfile",
	"image", "env", "env_file", "mount_zellij", "share_claude_projects",
}

// hasSensitiveFields checks whether a parsed project config contains any
// security-sensitive fields (at top level or in any profile).
func hasSensitiveFields(cfg *Config) []string {
	var found []string

	defaults := cfg.Defaults.AsProfile()
	found = append(found, profileSensitiveFields("(defaults)", defaults)...)

	for name, p := range cfg.Profiles {
		found = append(found, profileSensitiveFields(name, p)...)
	}

	return found
}

// sensitiveEntry is one security-sensitive setting found in a project config:
// key names the setting (a sensitiveFieldDescriptions key) and text is the
// line shown to the user.
type sensitiveEntry struct {
	key  string
	text string
}

func profileSensitiveFields(profileName string, p Profile) []string {
	entries := profileSensitiveEntries(profileName, p)
	found := make([]string, 0, len(entries))
	for _, e := range entries {
		found = append(found, e.text)
	}
	return found
}

func profileSensitiveEntries(profileName string, p Profile) []sensitiveEntry {
	var found []sensitiveEntry
	prefix := ""
	if profileName != "" {
		prefix = profileName + ": "
	}
	add := func(key, format string, args ...any) {
		found = append(found, sensitiveEntry{key: key, text: prefix + fmt.Sprintf(format, args...)})
	}

	if p.Worktree != nil {
		if p.Worktree.OnCreate != "" {
			add("worktree.on-create", "worktree.on-create = %q", p.Worktree.OnCreate)
		}
		if p.Worktree.OnEnd != "" {
			add("worktree.on-end", "worktree.on-end = %q", p.Worktree.OnEnd)
		}
	}
	for _, m := range p.Mounts {
		mode := "ro"
		if !m.IsReadOnly() {
			mode = "rw"
		}
		if m.Options != "" {
			mode += "," + m.Options
		}
		add("mounts", "mounts: %s → %s (%s)", m.Source, m.Target, mode)
	}
	if p.Dockerfile != "" {
		add("dockerfile", "dockerfile = %q", p.Dockerfile)
	}
	if p.Image != "" {
		add("image", "image = %q", p.Image)
	}
	envKeys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	for _, k := range envKeys {
		add("env", "env: %s=%s", k, p.Env[k])
	}
	for _, f := range p.EnvFile {
		add("env_file", "env_file = %q", f)
	}
	if len(p.Packages) > 0 {
		add("packages", "packages: %s", strings.Join(p.Packages, ", "))
	}
	if p.EffectiveMountZellij() {
		add("mount_zellij", "mount_zellij = true")
	}
	// Sharing is the default; a project file only matters when it turns
	// sharing back on over a user who disabled it.
	if p.ShareClaudeProjects != nil && *p.ShareClaudeProjects {
		add("share_claude_projects", "share_claude_projects = true")
	}

	return found
}

// trustDir returns the path to the trust store directory.
func trustDir() (string, error) {
	dir, err := globalConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "trusted"), nil
}

// trustFilePath returns the path to the trust hash file for a given config file.
func trustFilePath(configPath string) (string, error) {
	dir, err := trustDir()
	if err != nil {
		return "", err
	}
	pathHash := fmt.Sprintf("%x", sha256.Sum256([]byte(configPath)))
	return filepath.Join(dir, pathHash+".hash"), nil
}

// contentHash returns a hex-encoded SHA256 of the given data.
func contentHash(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// isTrusted checks if the given config file content has been previously approved.
// The hash covers the entire file content intentionally: even whitespace or comment
// changes trigger re-approval, erring on the side of security over convenience.
func isTrusted(configPath string, data []byte) (bool, error) {
	fp, err := trustFilePath(configPath)
	if err != nil {
		return false, err
	}

	stored, err := os.ReadFile(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}

	return strings.TrimSpace(string(stored)) == contentHash(data), nil
}

// saveTrust records the content hash of a trusted config file.
func saveTrust(configPath string, data []byte) error {
	fp, err := trustFilePath(configPath)
	if err != nil {
		return err
	}

	dir := filepath.Dir(fp)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	return os.WriteFile(fp, []byte(contentHash(data)+"\n"), 0600)
}

// IsTrustedContent reports whether data, as the content of the config file at
// configPath, has been approved as a whole by the user (the legacy whole-file
// approval, also recorded by AW_TRUST_PROJECT).
func IsTrustedContent(configPath string, data []byte) (bool, error) {
	return isTrusted(configPath, data)
}

// IsProfileTrusted reports whether loading profileName from the config file
// at configPath, whose content is data, would apply its sensitive settings
// without asking: the profile's scope has nothing sensitive, the whole file
// was approved, or the profile's sensitive settings were approved as they are.
func IsProfileTrusted(configPath string, data []byte, profileName string) (bool, error) {
	cfg, err := parseQuiet(data)
	if err != nil {
		return false, nil
	}
	scope := trustScopeFor(cfg, profileName)
	if len(scope.entries) == 0 {
		return true, nil
	}
	if ok, err := isTrusted(configPath, data); err != nil || ok {
		return ok, err
	}
	return isProfileTrusted(configPath, profileName, scope.hash)
}

// CanCarryTrust reports whether aw may keep the user's approval of
// profileName alive across its own rewrite of the config file at configPath,
// whose pre-write content is data.
//
// That holds when the content has no sensitive fields at all, when it was
// approved as a whole, or when profileName's scope has nothing sensitive or
// was approved as it is. A config that never tripped the trust prompt also
// never got a stored hash, yet nothing in it was withheld from the user —
// re-prompting after aw appends an image line would be asking them to approve
// aw's own edit.
//
// A profile whose sensitive settings were not approved stays un-carryable:
// blessing it here would approve whatever someone put in it.
func CanCarryTrust(configPath string, data []byte, profileName string) (bool, error) {
	cfg, err := parseQuiet(data)
	if err != nil {
		// Unparseable content cannot be vouched for.
		return false, nil
	}
	if len(hasSensitiveFields(cfg)) == 0 {
		return true, nil
	}
	return IsProfileTrusted(configPath, data, profileName)
}

// SaveTrust records data as the approved content of the whole config file at
// configPath, so that loading it later does not re-prompt for any profile.
//
// The stored hash covers the whole file, so blessing an unvetted file here
// would also approve any sensitive fields someone else put in it. aw's own
// rewrites go through CarryTrust instead.
func SaveTrust(configPath string, data []byte) error {
	return saveTrust(configPath, data)
}

// CarryTrust keeps the approval alive after aw rewrote the config file at
// configPath from oldData (nil when aw created the file) to newData on behalf
// of profileName. Only call it when CanCarryTrust allowed it for oldData.
//
// The whole-file approval is carried only when oldData already had it or had
// nothing to approve; otherwise only profileName's approval is renewed, so
// the rewrite never approves another profile's settings.
func CarryTrust(configPath string, oldData, newData []byte, profileName string) error {
	wholeFile := oldData == nil
	if !wholeFile {
		if cfg, err := parseQuiet(oldData); err == nil && len(hasSensitiveFields(cfg)) == 0 {
			wholeFile = true
		} else if ok, err := isTrusted(configPath, oldData); err != nil {
			return err
		} else {
			wholeFile = ok
		}
	}
	if wholeFile {
		if err := saveTrust(configPath, newData); err != nil {
			return err
		}
	}
	cfg, err := parseQuiet(newData)
	if err != nil {
		return err
	}
	scope := trustScopeFor(cfg, profileName)
	if len(scope.entries) == 0 {
		return nil
	}
	return saveProfileTrust(configPath, profileName, scope.hash)
}

// promptTrust displays the sensitive settings profileName would apply from
// the project config and asks the user for approval. Returns true if the user
// approves.
var promptTrust = func(configPath, profileName string, entries []sensitiveEntry) bool {
	fmt.Fprintf(os.Stderr, "\nProject config %s gives profile %q security-sensitive settings:\n\n", configPath, profileName)
	present := make(map[string]bool)
	for _, e := range entries {
		fmt.Fprintf(os.Stderr, "  - %s\n", e.text)
		present[e.key] = true
	}
	fmt.Fprintf(os.Stderr, "\nWhat these settings can do:\n")
	seen := make(map[string]bool)
	for _, key := range sensitiveFieldOrder {
		desc := sensitiveFieldDescriptions[key]
		if present[key] && !seen[desc] {
			fmt.Fprintf(os.Stderr, "  %s: %s\n", key, desc)
			seen[desc] = true
		}
	}
	fmt.Fprintf(os.Stderr, "\nDo you trust these settings for profile %q? [y/N] ", profileName)

	return readTrustAnswer(os.Stdin, os.Stderr)
}

// maxTrustAnswerAttempts caps how many times an unrecognized answer is
// re-prompted before the safe default ("no") wins.
const maxTrustAnswerAttempts = 3

// readTrustAnswer reads a yes/no answer from in, re-prompting on anything it
// does not recognize so that a typo like "u" is not silently taken as "no".
//
// An empty line keeps meaning "no": it is the documented [y/N] default, not a
// mistake. A closed or non-interactive stdin also means "no" and must not be
// re-prompted, otherwise a piped or CI invocation would spin forever.
func readTrustAnswer(in io.Reader, out io.Writer) bool {
	scanner := bufio.NewScanner(in)
	for attempt := 1; ; attempt++ {
		if !scanner.Scan() {
			return false
		}
		switch strings.TrimSpace(strings.ToLower(scanner.Text())) {
		case "y", "yes":
			return true
		case "", "n", "no":
			return false
		}
		if attempt >= maxTrustAnswerAttempts {
			_, _ = fmt.Fprintf(out, "No valid answer after %d attempts; treating it as 'no'.\n", maxTrustAnswerAttempts)
			return false
		}
		_, _ = fmt.Fprintf(out, "Please answer 'y' or 'n'. Do you trust this project config? [y/N] ")
	}
}

// stripSensitiveFields returns a copy of the config with sensitive fields removed.
func stripSensitiveFields(cfg *Config) *Config {
	stripped := *cfg
	stripped.Profiles = make(map[string]Profile, len(cfg.Profiles))

	defaults := cfg.Defaults.AsProfile()
	defaults = stripProfileSensitive(defaults)
	stripped.Defaults = ProfileDefaultsFromProfile(defaults)

	for name, p := range cfg.Profiles {
		stripped.Profiles[name] = stripProfileSensitive(p)
	}

	return &stripped
}

func stripProfileSensitive(p Profile) Profile {
	if p.Worktree != nil {
		wt := *p.Worktree
		wt.OnCreate = ""
		wt.OnEnd = ""
		p.Worktree = &wt
	}
	// Only values that grant something are removed. An explicit empty list or
	// a false switch narrows what the profile inherits (from the global
	// config, say) and is not a sensitive setting, so it is kept: dropping it
	// would silently bring the inherited access back.
	if len(p.Mounts) > 0 {
		p.Mounts = nil
	}
	if len(p.Packages) > 0 {
		p.Packages = nil
	}
	p.Dockerfile = ""
	p.Image = ""
	if len(p.Env) > 0 {
		p.Env = nil
	}
	if len(p.EnvFile) > 0 {
		p.EnvFile = nil
	}
	if p.MountZellij != nil && *p.MountZellij {
		p.MountZellij = nil
	}
	// Turning sharing off is always allowed; only turning it on is dropped.
	if p.ShareClaudeProjects != nil && *p.ShareClaudeProjects {
		p.ShareClaudeProjects = nil
	}
	return p
}

// trustScope is what the project config contributes to one profile's
// sensitive settings: the project's top-level defaults plus the project's
// own entry for that profile.
type trustScope struct {
	entries []sensitiveEntry
	hash    string
}

// sensitiveSubset holds exactly the fields stripProfileSensitive removes, so
// that approving a profile covers every one of them, including details the
// prompt abbreviates (mount options).
type sensitiveSubset struct {
	OnCreate            string            `json:"on_create,omitempty"`
	OnEnd               string            `json:"on_end,omitempty"`
	Mounts              []CustomMount     `json:"mounts,omitempty"`
	Packages            []string          `json:"packages,omitempty"`
	Dockerfile          string            `json:"dockerfile,omitempty"`
	Image               string            `json:"image,omitempty"`
	Env                 map[string]string `json:"env,omitempty"`
	EnvFile             []string          `json:"env_file,omitempty"`
	MountZellij         bool              `json:"mount_zellij,omitempty"`
	ShareClaudeProjects bool              `json:"share_claude_projects,omitempty"`
}

func sensitiveSubsetOf(p Profile) sensitiveSubset {
	s := sensitiveSubset{
		Mounts:              p.Mounts,
		Packages:            p.Packages,
		Dockerfile:          p.Dockerfile,
		Image:               p.Image,
		Env:                 p.Env,
		EnvFile:             p.EnvFile,
		MountZellij:         p.EffectiveMountZellij(),
		ShareClaudeProjects: p.ShareClaudeProjects != nil && *p.ShareClaudeProjects,
	}
	if p.Worktree != nil {
		s.OnCreate = p.Worktree.OnCreate
		s.OnEnd = p.Worktree.OnEnd
	}
	return s
}

// trustScopeFor computes profileName's trust scope from a parsed (not yet
// merged or path-resolved) project config.
func trustScopeFor(projectCfg *Config, profileName string) trustScope {
	defaults := projectCfg.Defaults.AsProfile()
	own := projectCfg.Profiles[profileName]

	var scope trustScope
	scope.entries = append(scope.entries, profileSensitiveEntries("(defaults)", defaults)...)
	scope.entries = append(scope.entries, profileSensitiveEntries(profileName, own)...)
	if len(scope.entries) == 0 {
		return scope
	}

	// encoding/json sorts map keys, so equal settings always hash equally.
	b, err := json.Marshal(struct {
		Profile  string          `json:"profile"`
		Defaults sensitiveSubset `json:"defaults"`
		Own      sensitiveSubset `json:"own"`
	}{profileName, sensitiveSubsetOf(defaults), sensitiveSubsetOf(own)})
	if err != nil {
		// Cannot happen for these types; an empty hash never matches a stored one.
		return scope
	}
	scope.hash = contentHash(b)
	return scope
}

// profileTrustFilePath returns where the approval of one profile's sensitive
// settings in the config file at configPath is stored.
func profileTrustFilePath(configPath, profileName string) (string, error) {
	dir, err := trustDir()
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(configPath+"\x00"+profileName)))
	return filepath.Join(dir, key+".profile.hash"), nil
}

func isProfileTrusted(configPath, profileName, hash string) (bool, error) {
	if hash == "" {
		return false, nil
	}
	fp, err := profileTrustFilePath(configPath, profileName)
	if err != nil {
		return false, err
	}
	stored, err := os.ReadFile(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(string(stored)) == hash, nil
}

func saveProfileTrust(configPath, profileName, hash string) error {
	fp, err := profileTrustFilePath(configPath, profileName)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(fp), 0700); err != nil {
		return err
	}
	return os.WriteFile(fp, []byte(hash+"\n"), 0600)
}

// pendingTrust records the project config settings that Load withheld until
// the user approves them for the profile they actually launch.
type pendingTrust struct {
	path   string
	raw    *Config               // project config as written, before env_file resolution
	scopes map[string]trustScope // profile name → scope; only non-empty scopes
	full   map[string]Profile    // profiles as they would be with everything applied
}

// gateProjectConfig decides, without prompting, how much of a parsed project
// config Load may apply up front.
//
// It returns the config to merge and, when something was withheld, the
// pending record that ConfirmProjectTrust later resolves per profile. Nothing
// is withheld when the config has no sensitive fields, was approved as a
// whole, or AW_TRUST_PROJECT approves it (which is recorded as a whole-file
// approval, as before).
func gateProjectConfig(configPath string, data []byte, cfg *Config) (*Config, *pendingTrust, error) {
	if len(hasSensitiveFields(cfg)) == 0 {
		return cfg, nil, nil
	}

	trusted, err := isTrusted(configPath, data)
	if err != nil {
		return nil, nil, fmt.Errorf("checking trust status: %w", err)
	}
	if trusted {
		return cfg, nil, nil
	}

	if isTrustEnvSet() {
		if err := saveTrust(configPath, data); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not save trust state: %v\n", err)
		}
		return cfg, nil, nil
	}

	// Scopes hash the settings as written (CarryTrust re-parses the file).
	// env_file resolution replaces slices and map entries rather than
	// editing them in place, so a copy with its own map stays as written.
	raw := *cfg
	raw.Profiles = maps.Clone(cfg.Profiles)
	pending := &pendingTrust{path: configPath, raw: &raw, scopes: make(map[string]trustScope)}
	return stripSensitiveFields(cfg), pending, nil
}

// ConfirmProjectTrust returns the profile name resolves to, asking the user
// first if the project config gives it security-sensitive settings that have
// not been approved yet.
//
// Load applies only the safe part of an unapproved project config, so that
// listing profiles or launching a profile the project file leaves alone never
// prompts. Commands call this once they know which profile they act on: on
// approval the profile comes back with the project's settings applied and the
// approval is remembered for those exact settings; on refusal it comes back
// with them stripped and nothing is remembered. AW_TRUST_PROJECT=1|true|yes
// approves without asking.
func ConfirmProjectTrust(cfg *Config, name string) (Profile, error) {
	safe, ok := cfg.Profiles[name]
	if !ok {
		return Profile{}, fmt.Errorf("profile %q not found", name)
	}
	pt := cfg.pendingTrust
	if pt == nil {
		return safe, nil
	}
	scope, gated := pt.scopes[name]
	full, hasFull := pt.full[name]
	if !gated || !hasFull {
		return safe, nil
	}

	approve := func() Profile {
		if err := saveProfileTrust(pt.path, name, scope.hash); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not save trust state: %v\n", err)
		}
		cfg.Profiles[name] = full
		delete(pt.scopes, name)
		return full
	}

	trusted, err := isProfileTrusted(pt.path, name, scope.hash)
	if err != nil {
		return Profile{}, fmt.Errorf("checking project config trust: %w", err)
	}
	if trusted {
		cfg.Profiles[name] = full
		delete(pt.scopes, name)
		return full, nil
	}
	if isTrustEnvSet() || promptTrust(pt.path, name, scope.entries) {
		return approve(), nil
	}

	fmt.Fprintf(os.Stderr, "Sensitive settings stripped from profile %q. Only safe settings applied.\n", name)
	delete(pt.scopes, name)
	return safe, nil
}
