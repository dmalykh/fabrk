package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/dmalykh/fabrk/internal/core"
	releasesgithub "github.com/dmalykh/fabrk/internal/services/releases/github"
)

const (
	latestRelease = "https://api.github.com/repos/dmalykh/fabrk/releases/latest"
	shortRevision = 7
)

func NewReleases(logger *slog.Logger) core.Releases {
	return releasesgithub.New(logger, releasesgithub.Config{URL: latestRelease})
}

// VersionName is the version as people see it: that of a release, or "dev" with the commit when Go knows it.
func VersionName(version string) string {
	if released(version) {
		return version
	}
	if revision, err := module.PseudoVersionRev(strings.TrimSuffix(version, semver.Build(version))); err == nil {
		return "dev " + revision[:min(len(revision), shortRevision)]
	}
	return "dev"
}

func released(version string) bool {
	return semver.IsValid(version) && semver.Prerelease(version) == "" && semver.Build(version) == ""
}

// Newer returns the newest release when it is newer than this version, or else nothing.
// A build that is no release asks nobody, because it can have more than the newest release.
func Newer(ctx context.Context, releases core.Releases, version string) (string, error) {
	if !released(version) {
		return "", nil
	}
	latest, err := releases.Latest(ctx)
	if err != nil || semver.Compare(latest, version) <= 0 {
		return "", err
	}
	return latest, nil
}

// UpgradeCommand is how a person gets the newest release, which depends on how this binary was installed.
func UpgradeCommand(exe string) string {
	if path, err := filepath.EvalSymlinks(exe); err == nil {
		exe = path
	}
	if strings.Contains(exe, "/Cellar/") {
		return "brew update && brew upgrade fabrk"
	}
	return "go install github.com/dmalykh/fabrk/cmd/fabrk@latest"
}
