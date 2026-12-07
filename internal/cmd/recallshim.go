package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/konono/aw/v4/internal/recallshim"
	"github.com/konono/aw/v4/internal/version"
)

// RecallShimCmd manages the claude stand-in that makes claude-recall resume
// sessions in an aw container.
type RecallShimCmd struct {
	Install   RecallShimInstallCmd   `cmd:"" help:"Install the claude shim for claude-recall."`
	Uninstall RecallShimUninstallCmd `cmd:"" help:"Remove the claude shim."`
	Path      RecallShimPathCmd      `cmd:"" help:"Print the shim directory (put it first on recall's PATH)."`
}

type recallShimDirFlag struct {
	Dir string `name:"dir" help:"Shim directory (default: ~/.local/share/aw/recall-shim)." type:"path"`
}

func (f recallShimDirFlag) dir() (string, error) {
	if f.Dir != "" {
		return f.Dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return recallshim.DefaultDir(home), nil
}

// RecallShimInstallCmd writes the shim.
type RecallShimInstallCmd struct {
	recallShimDirFlag
}

// RecallShimUninstallCmd removes the shim.
type RecallShimUninstallCmd struct {
	recallShimDirFlag
}

// RecallShimPathCmd prints the shim directory.
type RecallShimPathCmd struct {
	recallShimDirFlag
}

func (c *RecallShimInstallCmd) Run() error {
	dir, err := c.dir()
	if err != nil {
		return err
	}
	awPath, err := stableAwPath()
	if err != nil {
		return err
	}
	path, err := recallshim.Install(dir, awPath, version.Version)
	if err != nil {
		return err
	}
	fmt.Printf("Installed %s (runs %s)\n\n", path, awPath)
	fmt.Println("Put it first on claude-recall's PATH only, e.g. in ~/.zshrc or ~/.bashrc:")
	fmt.Println()
	fmt.Printf("  alias recall='PATH=%s:\"$PATH\" recall'\n", shellQuoteForAlias(dir))
	fmt.Println()
	fmt.Println("Resuming a session from recall (Enter) then runs `aw run -- claude -r <id>` in the")
	fmt.Println("session's folder. AW_RECALL_MODE=auto limits that to folders with an aw config,")
	fmt.Println("AW_RECALL_MODE=host turns it off, and AW_RECALL_PROFILE picks the profile.")
	return nil
}

func (c *RecallShimUninstallCmd) Run() error {
	dir, err := c.dir()
	if err != nil {
		return err
	}
	removed, err := recallshim.Uninstall(dir)
	if err != nil {
		return err
	}
	if !removed {
		fmt.Printf("No shim in %s\n", dir)
		return nil
	}
	fmt.Printf("Removed %s\n", filepath.Join(dir, recallshim.FileName))
	fmt.Println("Remember to drop the recall alias from your shell config.")
	return nil
}

func (c *RecallShimPathCmd) Run() error {
	dir, err := c.dir()
	if err != nil {
		return err
	}
	fmt.Println(dir)
	return nil
}

// stableAwPath returns the path the shim should run aw by. It prefers the
// `aw` found on PATH when that is this very binary, since installers such
// as mise or Homebrew put a stable name on PATH that points at a versioned
// file, and an upgrade would leave a shim holding the versioned path broken.
func stableAwPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("finding the aw binary: %w", err)
	}
	if onPath, err := exec.LookPath("aw"); err == nil {
		if abs, err := filepath.Abs(onPath); err == nil && sameFile(abs, self) {
			return abs, nil
		}
	}
	return filepath.Abs(self)
}

func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// shellQuoteForAlias quotes dir for use inside the single-quoted alias the
// install message suggests.
func shellQuoteForAlias(dir string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(home, dir); err == nil && rel != "." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, "..") {
			return `"$HOME/` + rel + `"`
		}
	}
	return `"` + dir + `"`
}
