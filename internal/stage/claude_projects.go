package stage

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/konono/aw/v4/internal/docker"
	"github.com/konono/aw/v4/internal/pipeline"
	"github.com/konono/aw/v4/internal/platform"
	"github.com/konono/aw/v4/internal/toolinfo"
)

// claudeProjectDirMaxLen is the longest project directory name Claude Code
// writes as-is. Longer names are shortened with a hash whose exact form aw
// does not reproduce, so those projects are not shared.
const claudeProjectDirMaxLen = 200

// claudeMigratedMarker is left in a project directory of the old, aw-only
// transcript store once its files have been copied to the host store, so the
// copy runs once and a transcript deleted on the host is not brought back.
const claudeMigratedMarker = ".aw-migrated-to-host"

// claudeProjectDirName returns the directory Claude Code keeps a project's
// transcripts in under projects/: the working directory with every character
// other than an ASCII letter or digit replaced by "-". Claude Code does this
// on UTF-16 code units, so a character outside the BMP becomes two dashes.
// ok is false when the name is too long to reproduce.
func claudeProjectDirName(dir string) (name string, ok bool) {
	var b strings.Builder
	for _, r := range dir {
		switch {
		case r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	name = b.String()
	if name == "" || len(name) > claudeProjectDirMaxLen {
		return "", false
	}
	return name, true
}

// claudeProjectsShadowDir is a sibling of the tool's staging directory. Each
// project gets its own directory under it, which is mounted over
// toolContainerDir/projects. aw's own staging directory is mounted into the
// container as a whole, and its projects/ still holds the aw-only transcripts
// of every project; the shadow hides them so a container only sees the
// current project.
const claudeProjectsShadowDir = "claude-projects-shadow"

// toContainerPath maps a host path to the path the container sees. A
// variable so tests can exercise the Windows mapping on any OS.
var toContainerPath = platform.ToContainerPath

// claudeProjectsMounts shares the host's transcript directory for the current
// project with the container, so sessions started in aw sit next to the
// host's and the host's tools (claude -r, claude-recall) see them.
//
// It returns two mounts, in order:
//
//  1. an empty directory over toolContainerDir/projects, hiding the
//     transcripts other projects left in aw's staging directory
//  2. the host's directory for this project, on top of it
//
// So the container sees neither the host's nor aw's transcripts of other
// projects. A transcript Claude Code writes for some other folder it was
// started in inside the container lands in the shadow directory. The shadow
// belongs to the current project alone, so containers of other projects never
// see it, and the host does not either.
//
// Before the first mount, transcripts the container wrote to aw's staging
// directory for this project are copied over without replacing anything on
// the host.
//
// It returns nil when the tool is not Claude Code, sharing is turned off, or
// the project directory name cannot be reproduced.
func claudeProjectsMounts(ec *pipeline.ExecutionContext, tool, toolStageDir, toolContainerDir string) ([]docker.Mount, error) {
	if tool != "claude" || toolStageDir == "" || toolContainerDir == "" || !ec.Profile.EffectiveShareClaudeProjects() {
		return nil, nil
	}

	hostName, ok := claudeProjectDirName(ec.WorkDir)
	if !ok {
		fmt.Fprintf(os.Stderr, "Warning: share_claude_projects: project path is too long to share; this session's transcript stays in aw's store\n")
		return nil, nil
	}
	// Claude Code in the container names the directory after the path it
	// sees, which differs from the host path on Windows (C:\x -> /c/x).
	containerName, ok := claudeProjectDirName(toContainerPath(ec.WorkDir))
	if !ok {
		fmt.Fprintf(os.Stderr, "Warning: share_claude_projects: project path is too long to share; this session's transcript stays in aw's store\n")
		return nil, nil
	}

	hostDir := filepath.Join(hostClaudeConfigDir(ec.HomeDir), "projects", hostName)
	if err := os.MkdirAll(hostDir, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", hostDir, err)
	}

	// Earlier aw sessions were saved under the name the container saw.
	oldDir := filepath.Join(toolStageDir, "projects", containerName)
	n, err := migrateClaudeProject(oldDir, hostDir)
	if err != nil {
		return nil, fmt.Errorf("moving transcripts from %s to %s: %w", oldDir, hostDir, err)
	}
	if n > 0 {
		fmt.Fprintf(os.Stderr, "Copied %d file(s) of earlier aw sessions to %s (nothing was overwritten)\n", n, hostDir)
	}

	shadowDir := filepath.Join(filepath.Dir(toolStageDir), claudeProjectsShadowDir, containerName)
	// The mount point for the project is created up front so the runtime
	// does not have to.
	if err := os.MkdirAll(filepath.Join(shadowDir, containerName), 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", shadowDir, err)
	}

	projectsTarget := path.Join(toolContainerDir, "projects")
	return []docker.Mount{
		{Source: shadowDir, Target: projectsTarget, Options: "z"},
		{Source: hostDir, Target: path.Join(projectsTarget, containerName), Options: "z"},
	}, nil
}

// hostClaudeConfigDir is where the host's Claude Code keeps its config and
// transcripts: CLAUDE_CONFIG_DIR, as Claude Code and claude-recall read it,
// then aw's own CLAUDE_HOME / ~/.claude.
func hostClaudeConfigDir(homeDir string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return toolinfo.HomePath("claude", homeDir)
}

// migrateClaudeProject copies the files under oldDir into hostDir, skipping
// any file that already exists there, and keeps their modification times so
// Claude Code's transcript cleanup still sees their real age. When done it
// leaves claudeMigratedMarker in oldDir; later calls find it and do nothing.
// oldDir itself is left in place. It returns how many files were copied.
func migrateClaudeProject(oldDir, hostDir string) (int, error) {
	info, err := os.Stat(oldDir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, nil
	}
	marker := filepath.Join(oldDir, claudeMigratedMarker)
	if _, err := os.Stat(marker); err == nil {
		return 0, nil
	}

	copied := 0
	err = filepath.WalkDir(oldDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(oldDir, p)
		if err != nil {
			return err
		}
		target := filepath.Join(hostDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if _, err := os.Lstat(target); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		wrote, err := copyFileNoClobber(p, target)
		if err != nil {
			return err
		}
		if wrote {
			copied++
		}
		return nil
	})
	if err != nil {
		return copied, err
	}

	if err := os.WriteFile(marker, []byte("transcripts copied to "+hostDir+"\n"), 0o600); err != nil {
		return copied, err
	}
	return copied, nil
}

// copyFileNoClobber copies src to dst and keeps src's mode and mtime. If dst
// already exists, even one created in the meantime, it is left alone and
// wrote is false.
func copyFileNoClobber(src, dst string) (wrote bool, err error) {
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer func() { _ = in.Close() }()

	info, err := in.Stat()
	if err != nil {
		return false, err
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if os.IsExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return true, err
	}
	if err := out.Close(); err != nil {
		return true, err
	}
	return true, os.Chtimes(dst, info.ModTime(), info.ModTime())
}
