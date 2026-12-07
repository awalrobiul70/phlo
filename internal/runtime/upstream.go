package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"phlo/internal/errs"
)

// The vendors' own release feeds. Tests point these at a local server.
var (
	// ComposerBase serves /versions, /download/{version}/composer.phar and its .sha256sum.
	ComposerBase = "https://getcomposer.org"
	// GitLatestURL is the GitHub release feed of Git for Windows, which publishes MinGit.
	GitLatestURL = "https://api.github.com/repos/git-for-windows/git/releases/latest"
	// GitDownloadPrefix is the only place a MinGit download may come from.
	GitDownloadPrefix = "https://github.com/git-for-windows/git/releases/download/"
)

const maxFeed = 4 << 20

var (
	composerVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	minGitAssetRe     = regexp.MustCompile(`^MinGit-([0-9]+(?:\.[0-9]+){1,3})-(64-bit|arm64)\.zip$`)
	sha256Re          = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// LatestComposer asks getcomposer.org for the newest stable release and its checksum.
func LatestComposer(ctx context.Context) (Artifact, error) {
	body, err := getFeed(ctx, ComposerBase+"/versions", "")
	if err != nil {
		return Artifact{}, err
	}
	var feed struct {
		Stable []struct {
			Path    string `json:"path"`
			Version string `json:"version"`
		} `json:"stable"`
	}
	if err := json.Unmarshal(body, &feed); err != nil || len(feed.Stable) == 0 {
		return Artifact{}, errs.New("getcomposer.org did not list a stable Composer release")
	}
	latest := feed.Stable[0]
	want := "/download/" + latest.Version + "/composer.phar"
	if !composerVersionRe.MatchString(latest.Version) || latest.Path != want {
		return Artifact{}, errs.New("getcomposer.org listed an unexpected Composer download")
	}
	sum, err := getFeed(ctx, ComposerBase+latest.Path+".sha256sum", "")
	if err != nil {
		return Artifact{}, err
	}
	fields := strings.Fields(string(sum))
	if len(fields) == 0 || !sha256Re.MatchString(fields[0]) {
		return Artifact{}, errs.New("getcomposer.org did not publish a SHA-256 checksum for Composer " + latest.Version)
	}
	return Artifact{
		Version: latest.Version,
		URL:     ComposerBase + latest.Path,
		SHA256:  strings.ToLower(fields[0]),
		Format:  "file",
		Bin:     "composer.phar",
	}, nil
}

// LatestGit asks Git for Windows for the newest MinGit. The checksum is the SHA-256 digest GitHub
// computed for the release asset. Only Windows has a download; Linux uses the distribution's Git.
func LatestGit(ctx context.Context, goos, goarch string) (Artifact, error) {
	suffix := ""
	switch {
	case goos != "windows":
		return Artifact{}, errs.New("Linux uses the Git from your distribution. Phlo does not download one.")
	case goarch == "amd64":
		suffix = "64-bit"
	case goarch == "arm64":
		suffix = "arm64"
	default:
		return Artifact{}, errs.New("Git for Windows has no MinGit for " + goarch)
	}
	body, err := getFeed(ctx, GitLatestURL, "application/vnd.github+json")
	if err != nil {
		return Artifact{}, err
	}
	var release struct {
		Draft      bool `json:"draft"`
		Prerelease bool `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return Artifact{}, errs.New("Git for Windows sent a release list Phlo could not read")
	}
	if release.Draft || release.Prerelease {
		return Artifact{}, errs.New("the newest Git for Windows release is not a final one")
	}
	for _, asset := range release.Assets {
		match := minGitAssetRe.FindStringSubmatch(asset.Name)
		if match == nil || match[2] != suffix {
			continue
		}
		sum, ok := strings.CutPrefix(asset.Digest, "sha256:")
		if !ok || !sha256Re.MatchString(sum) {
			return Artifact{}, errs.New("GitHub did not publish a SHA-256 digest for " + asset.Name + ", so Phlo will not install it")
		}
		if !strings.HasPrefix(asset.URL, GitDownloadPrefix) || !strings.HasSuffix(asset.URL, "/"+asset.Name) {
			return Artifact{}, errs.New("Git for Windows listed an unexpected download address for " + asset.Name)
		}
		return Artifact{
			Version: match[1],
			OS:      goos,
			Arch:    goarch,
			URL:     asset.URL,
			SHA256:  strings.ToLower(sum),
			Format:  "zip",
			Bin:     "cmd/git.exe",
		}, nil
	}
	return Artifact{}, errs.New("the newest Git for Windows release has no MinGit " + suffix + " zip")
}

func getFeed(ctx context.Context, rawURL, accept string) ([]byte, error) {
	if !allowed(rawURL) {
		return nil, fmt.Errorf("refusing to read %s", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Phlo/0.1")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: checkRedirect}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errs.New("could not reach " + req.URL.Host + ": " + err.Error())
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errs.New(fmt.Sprintf("%s answered %d", req.URL.Host, resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeed+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFeed {
		return nil, errs.New(req.URL.Host + " sent more data than expected")
	}
	return body, nil
}
