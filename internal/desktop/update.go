package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
	"golang.org/x/mod/semver"
)

const (
	repository   = "Shawshank01/VidButler-GO"
	releasesPage = repositoryURL + "/releases"
	releaseAPI   = "https://api.github.com/repos/" + repository + "/releases/latest"
)

const (
	updateRunning = iota
	updateRestarting
	updateQuitting
)

type UpdateCheck struct {
	Supported        bool   `json:"supported"`
	InstallSupported bool   `json:"installSupported"`
	HasUpdate        bool   `json:"hasUpdate"`
	CurrentVersion   string `json:"currentVersion"`
	Version          string `json:"version,omitempty"`
	ReleaseURL       string `json:"releaseUrl"`
	ReleaseNotes     string `json:"releaseNotes,omitempty"`
	Downloaded       bool   `json:"downloaded,omitempty"`
	Error            bool   `json:"error,omitempty"`
	Message          string `json:"message"`
}

type updateInstaller interface {
	Check(context.Context) (*updater.Release, error)
	DownloadAndInstall(context.Context) error
	Restart(context.Context) error
}

type appUpdates struct {
	current    string
	artifact   string
	installer  updateInstaller
	client     *http.Client
	endpoint   string
	mu         sync.Mutex
	offered    string
	downloaded string
	exitState  atomic.Uint32
}

func initInstaller(native *updater.Updater, build BuildInfo, pkg packaging) (updateInstaller, error) {
	if !pkg.installed || pkg.store || pkg.artifact == "" || build.UpdatePublicKey == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(build.UpdatePublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid Ed25519 update public key")
	}
	var p updater.Provider
	var installer updateInstaller = native
	if pkg.artifact == ".dmg" {
		p = &macUpdateProvider{key: key, client: http.DefaultClient, endpoint: releaseAPI, downloads: releasesPage + "/download/"}
		installer = &macUpdateInstaller{native: native}
	} else {
		p, err = endpoint.New(endpoint.Config{
			URL: releasesPage + "/latest/download/vidbutler-update.json", HTTPClient: http.DefaultClient,
		})
		if err != nil {
			return nil, err
		}
	}
	err = native.Init(updater.Config{
		CurrentVersion: strings.TrimPrefix(build.Version, "v"),
		Providers:      []updater.Provider{p}, PublicKey: key, Window: updater.WindowNone,
	})
	if err != nil {
		return nil, err
	}
	return installer, nil
}

func (d *Desktop) CheckAppUpdate(ctx context.Context, onLaunch bool) UpdateCheck {
	if d.packaging.store || (onLaunch && (!d.packaging.installed || os.Getenv("VIDBUTLER_SKIP_LAUNCH_UPDATE_CHECK") == "1")) {
		return UpdateCheck{CurrentVersion: d.build.Version, ReleaseURL: releasesPage}
	}
	return d.updates.check(ctx)
}

func (u *appUpdates) check(ctx context.Context) UpdateCheck {
	result := UpdateCheck{Supported: true, CurrentVersion: u.current, ReleaseURL: releasesPage}
	if !u.mu.TryLock() {
		result.Error = true
		result.Message = "An update operation is already running."
		return result
	}
	defer u.mu.Unlock()
	u.offered = ""
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tag, notes, err := u.latestRelease(ctx)
	if err != nil {
		result.Error = true
		result.Message = err.Error()
		return result
	}
	result.Version = strings.TrimPrefix(tag, "v")
	if semver.Compare(versionTag(tag), versionTag(u.current)) <= 0 {
		return result
	}
	result.HasUpdate = true
	result.ReleaseURL = releasesPage + "/tag/" + url.PathEscape(tag)
	result.ReleaseNotes = notes
	if u.installer == nil {
		return result
	}
	if u.downloaded == result.Version {
		result.InstallSupported, result.Downloaded = true, true
		return result
	}
	release, err := u.installer.Check(ctx)
	if err == nil && u.canInstall(release, tag) {
		u.offered = result.Version
		result.InstallSupported = true
	}
	return result
}

func versionTag(version string) string { return "v" + strings.TrimPrefix(version, "v") }

func (u *appUpdates) latestRelease(ctx context.Context) (string, string, error) {
	if !semver.IsValid(versionTag(u.current)) {
		return "", "", errors.New("the running build has an invalid version")
	}
	release, err := fetchGitHubRelease(ctx, u.client, u.endpoint)
	notes, _ := macUpdateNotes(release.Body)
	return release.Tag, notes, err
}

type githubRelease struct {
	Tag        string `json:"tag_name"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

func fetchGitHubRelease(ctx context.Context, client *http.Client, address string) (githubRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return githubRelease{}, errors.New("could not reach GitHub Releases")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return githubRelease{}, errors.New("no public release found for VidButler-GO on GitHub")
	}
	if resp.StatusCode != http.StatusOK {
		return githubRelease{}, fmt.Errorf("unexpected HTTP status %d from GitHub Releases", resp.StatusCode)
	}
	var release githubRelease
	const maxRelease = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRelease+1))
	if err != nil || len(data) > maxRelease || json.Unmarshal(data, &release) != nil ||
		release.Draft || release.Prerelease || !semver.IsValid(versionTag(release.Tag)) {
		return githubRelease{}, errors.New("invalid release information from GitHub")
	}
	return release, nil
}

func (u *appUpdates) canInstall(release *updater.Release, tag string) bool {
	if release == nil || versionTag(release.Version) != versionTag(tag) ||
		release.Verification == nil || release.Verification.SignatureAlgo != "ed25519" ||
		len(release.Verification.Signature) != ed25519.SignatureSize {
		return false
	}
	name := strings.ToLower(release.Artifact.Filename)
	if u.artifact == ".appimage" {
		arch := release.Artifact.Arch
		switch arch {
		case "amd64":
			arch = "x64"
		case "arm64":
		default:
			return false
		}
		return release.Artifact.Platform == "linux" && release.Artifact.Size > 0 &&
			name == "vidbutler-linux-"+arch+"-"+strings.TrimPrefix(tag, "v")+".appimage" &&
			release.Verification.DigestAlgo == "sha256" && len(release.Verification.Digest) == sha256.Size
	}
	if u.artifact == ".exe" {
		return name == "vidbutler.exe"
	}
	return u.artifact != "" && filepath.Ext(name) == u.artifact
}

func (d *Desktop) DownloadAppUpdate(ctx context.Context, version string) error {
	if !d.updateCleanup.TryLock() {
		return errOperationBusy
	}
	defer d.updateCleanup.Unlock()
	d.mu.Lock()
	deleted := d.clearWebData
	d.mu.Unlock()
	if deleted {
		return errOperationBusy
	}
	if d.clearUpdateProgress != nil {
		defer d.clearUpdateProgress()
	}
	return d.updates.download(ctx, version)
}

func (u *appUpdates) download(ctx context.Context, version string) error {
	if !u.mu.TryLock() {
		return errors.New("an update operation is already running")
	}
	defer u.mu.Unlock()
	if u.installer == nil || version == "" || version != u.offered {
		return errors.New("the requested update is unavailable")
	}
	u.downloaded = ""
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	if err := u.installer.DownloadAndInstall(ctx); err != nil {
		return err
	}
	u.downloaded = version
	return nil
}

func (d *Desktop) InstallAppUpdate(ctx context.Context, version string) error {
	ctx, _, finish, err := d.begin(ctx, false)
	if err != nil {
		return err
	}
	defer finish()
	return d.updates.restart(ctx, version)
}

func (u *appUpdates) restart(ctx context.Context, version string) error {
	if !u.mu.TryLock() {
		return errors.New("an update operation is already running")
	}
	defer u.mu.Unlock()
	if u.installer == nil || version == "" || version != u.downloaded {
		return errors.New("the requested update has not been downloaded")
	}
	if !u.exitState.CompareAndSwap(updateRunning, updateRestarting) {
		return errors.New("VidButler is already quitting or restarting")
	}
	if err := u.installer.Restart(ctx); err != nil {
		u.exitState.Store(updateRunning)
		return err
	}
	return nil
}

func removeStagedUpdate(native *updater.Updater) {
	if path := native.DownloadedPath(); path != "" {
		dir := filepath.Dir(path)
		if strings.HasPrefix(filepath.Base(dir), "wails-update-") {
			_ = os.RemoveAll(dir)
		}
	}
}
