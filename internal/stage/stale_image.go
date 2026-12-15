package stage

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/distribution/reference"

	"github.com/konono/aw/v4/internal/profile"
	"github.com/konono/aw/v4/internal/update"
)

// officialImageTag matches the tags of official prebuilt images:
// <version>-<os> and <version>-<os>-<arch>, where <os> is a known OS
// template. Version-less tags such as "latest" or "debian13", unknown OS
// names and extra suffixes do not match and are never reported as stale.
var officialImageTag = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)-(` +
	strings.Join(profile.OSTemplateNames(), "|") + `)(-(amd64|arm64))?$`)

// staleOfficialImageVersion returns the version of imageName when it is an
// official prebuilt image (OfficialImageRegistry/aw-<tool>) whose version is
// older than current. It returns "" for custom images, images from other
// registries, version-less tags, and versions that cannot be compared.
func staleOfficialImageVersion(imageName, current string) string {
	named, err := reference.ParseNormalizedNamed(imageName)
	if err != nil {
		return ""
	}
	// A digest pins exact content, so the tag next to it is only a label.
	if _, ok := named.(reference.Digested); ok {
		return ""
	}
	tagged, ok := named.(reference.Tagged)
	if !ok {
		return ""
	}
	repo := reference.Domain(named) + "/" + reference.Path(named)
	prefix := OfficialImageRegistry + "/aw-"
	if !strings.HasPrefix(repo, prefix) || strings.Contains(strings.TrimPrefix(repo, prefix), "/") {
		return ""
	}
	m := officialImageTag.FindStringSubmatch(tagged.Tag())
	if m == nil {
		return ""
	}
	newer, err := update.IsNewer(current, m[1])
	if err != nil || !newer {
		return ""
	}
	return m[1]
}

// staleOfficialImageWarning returns a warning for a profile whose image:
// pins an official image older than the running aw, or "" otherwise.
func staleOfficialImageWarning(profileName, imageName, current string) string {
	pinned := staleOfficialImageVersion(imageName, current)
	if pinned == "" {
		return ""
	}
	return fmt.Sprintf("Warning: profile '%s' pins the official image '%s' (%s), which is older than aw %s.\n"+
		"  Updates to aw do not reach this image. Remove 'image:' from the profile to use the image for this version.\n",
		profileName, imageName, pinned, current)
}
