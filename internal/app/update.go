package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"phlo/internal/api"
	"phlo/internal/errs"
	phloruntime "phlo/internal/runtime"
)

// updatableLabels are the components the Runtimes page can bring up to date from the vendor.
var updatableLabels = map[string]string{"git": "Git", "composer": "Composer"}

func (a *App) latestUpstream(ctx context.Context, component string) (phloruntime.Artifact, error) {
	switch component {
	case "git":
		return phloruntime.LatestGit(ctx, runtime.GOOS, runtime.GOARCH)
	case "composer":
		return phloruntime.LatestComposer(ctx)
	}
	return phloruntime.Artifact{}, errs.New("only Git and Composer can be updated")
}

// composerVersion is the installed Composer release: the version file when present, else the
// manifest pin, else empty when composer.phar is missing. The caller holds a.mu.
func (a *App) composerVersion() string {
	if _, err := os.Stat(a.Layout.ComposerFile()); err != nil {
		return ""
	}
	if body, err := os.ReadFile(a.Layout.ComposerVersionFile()); err == nil {
		if version := strings.TrimSpace(string(body)); version != "" {
			return version
		}
	}
	if a.Manifest.Composer != nil {
		return a.Manifest.Composer.Version
	}
	return ""
}

func (a *App) writeComposerVersion(version string) error {
	return os.WriteFile(a.Layout.ComposerVersionFile(), []byte(version+"\n"), 0o644)
}

// installedUpstream returns the version in use and the newest version on disk. The caller holds a.mu.
func (a *App) installedUpstream(component string) (inUse, newest string) {
	if component == "composer" {
		version := a.composerVersion()
		return version, version
	}
	list := phloruntime.ListTool(a.Manifest, a.Layout, component, runtime.GOOS, runtime.GOARCH)
	for _, item := range list {
		if item.Installed {
			newest = item.Version
		}
	}
	selected := phloruntime.SelectedVersion(a.Config.Tool(component), list)
	if _, err := phloruntime.ResolveTool(a.Manifest, a.Layout, component, selected, runtime.GOOS, runtime.GOARCH); err == nil {
		return selected, newest
	}
	return newest, newest
}

// CheckRuntimeUpdate asks the vendor (getcomposer.org, Git for Windows) for its newest release and
// compares it with what is installed. Nothing is downloaded.
func (a *App) CheckRuntimeUpdate(ctx context.Context, component string) (api.UpdateCheck, error) {
	label, ok := updatableLabels[component]
	if !ok {
		return api.UpdateCheck{}, errs.New("only Git and Composer can be updated")
	}
	art, err := a.latestUpstream(ctx, component)
	if err != nil {
		return api.UpdateCheck{}, err
	}
	a.mu.Lock()
	inUse, newest := a.installedUpstream(component)
	a.mu.Unlock()
	check := api.UpdateCheck{Component: component, Label: label, Installed: inUse, Latest: art.Version}
	switch {
	case newest == "":
		check.Available = true
		check.Message = label + " is not installed. The newest release is " + art.Version + "."
	case phloruntime.CompareVersions(art.Version, newest) > 0:
		check.Available = true
		check.Message = label + " " + art.Version + " is available. You have " + inUse + "."
	default:
		check.Message = label + " " + inUse + " is the newest release."
	}
	return check, nil
}

// UpdateRuntime downloads the vendor's newest Git or Composer, checks its SHA-256, and switches to
// it. The older build stays on disk: Git in runtime/git/{version}, Composer as
// runtime/composer/composer-{version}.phar.
func (a *App) UpdateRuntime(ctx context.Context, component string) (string, error) {
	label, ok := updatableLabels[component]
	if !ok {
		return "", errs.New("only Git and Composer can be updated")
	}
	if !a.toolUpdateMu.TryLock() {
		return "", errs.New("An update is already running.")
	}
	defer a.toolUpdateMu.Unlock()
	art, err := a.latestUpstream(ctx, component)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	_, newest := a.installedUpstream(component)
	a.mu.Unlock()
	if newest != "" && phloruntime.CompareVersions(art.Version, newest) <= 0 {
		return "", nil
	}
	if component == "composer" {
		return "", a.replaceComposer(ctx, art)
	}
	dest := a.Layout.VersionedToolDir(component, art.Version)
	if err := phloruntime.Fetch(ctx, art, dest); err != nil {
		return "", errs.New("could not install " + label + " " + art.Version + ": " + err.Error())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.setToolLocked(component, art.Version)
}

// replaceComposer fetches the new composer.phar next to the old one, moves the old file aside as
// composer-{version}.phar, and puts the new one in its place.
func (a *App) replaceComposer(ctx context.Context, art phloruntime.Artifact) error {
	staging := a.Layout.Cache("composer-update")
	defer os.RemoveAll(staging)
	if err := phloruntime.Fetch(ctx, art, staging); err != nil {
		return errs.New("could not install Composer " + art.Version + ": " + err.Error())
	}
	fresh := filepath.Join(staging, "composer.phar")
	a.mu.Lock()
	defer a.mu.Unlock()
	file := a.Layout.ComposerFile()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	backup := ""
	if _, err := os.Stat(file); err == nil {
		name := "composer-previous.phar"
		if old := a.composerVersion(); old != "" {
			name = "composer-" + old + ".phar"
		}
		backup = filepath.Join(filepath.Dir(file), name)
		_ = os.Remove(backup)
		if err := os.Rename(file, backup); err != nil {
			return errs.New("Composer is in use, so Phlo could not replace it: " + err.Error())
		}
	}
	if err := os.Rename(fresh, file); err != nil {
		if backup != "" {
			_ = os.Rename(backup, file)
		}
		return err
	}
	return a.writeComposerVersion(art.Version)
}
