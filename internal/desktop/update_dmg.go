package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"golang.org/x/mod/semver"
)

const (
	macUpdateMarker = "<!-- vidbutler-macos-update: "
	macUpdateEnd    = " -->"
	maxUpdateDMG    = 2 << 30
)

type macUpdateManifest struct {
	Version   string                       `json:"version"`
	Artifacts map[string]macUpdateArtifact `json:"artifacts"`
}

type macUpdateArtifact struct {
	Size      int64  `json:"size"`
	Digest    []byte `json:"digest"`
	Signature []byte `json:"signature"`
}

func macUpdateNotes(body string) (notes, manifest string) {
	before, after, found := strings.Cut(body, macUpdateMarker)
	if found {
		if payload, rest, ok := strings.Cut(after, macUpdateEnd); ok {
			return strings.TrimSpace(before + rest), payload
		}
	}
	return strings.TrimSpace(body), ""
}

type macUpdateProvider struct {
	key                 ed25519.PublicKey
	client              *http.Client
	endpoint, downloads string
}

func (*macUpdateProvider) Name() string { return "github-dmg" }

func (p *macUpdateProvider) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	arch := req.Arch
	if arch == "amd64" {
		arch = "x64"
	}
	if req.Platform != "darwin" || (arch != "x64" && arch != "arm64") {
		return nil, nil
	}
	release, err := fetchGitHubRelease(ctx, p.client, p.endpoint)
	if err != nil {
		return nil, err
	}
	if semver.Compare(versionTag(release.Tag), versionTag(req.CurrentVersion)) <= 0 {
		return nil, nil
	}
	notes, payload := macUpdateNotes(release.Body)
	if payload == "" {
		return nil, nil
	}
	version := strings.TrimPrefix(release.Tag, "v")
	var manifest macUpdateManifest
	if json.Unmarshal([]byte(payload), &manifest) != nil || manifest.Version != version {
		return nil, errors.New("invalid macOS update metadata")
	}
	artifact, found := manifest.Artifacts[req.Arch]
	if !found {
		return nil, nil
	}
	if artifact.Size <= 0 || artifact.Size > maxUpdateDMG || len(artifact.Digest) != sha256.Size ||
		!ed25519.Verify(p.key, artifact.Digest, artifact.Signature) {
		return nil, errors.New("invalid macOS update signature")
	}
	return &updater.Release{
		Version: version,
		Notes:   notes,
		Artifact: updater.Artifact{
			Filename: fmt.Sprintf("VidButler-mac-%s-%s.dmg", arch, version),
			Size:     artifact.Size, Platform: req.Platform, Arch: req.Arch,
		},
		Verification: &updater.Verification{
			DigestAlgo: "sha256", Digest: artifact.Digest,
			SignatureAlgo: "ed25519", Signature: artifact.Signature,
		},
	}, nil
}

func (p *macUpdateProvider) Download(ctx context.Context, release *updater.Release, dst io.Writer, progress func(int64, int64)) error {
	address := p.downloads + url.PathEscape(versionTag(release.Version)) + "/" + url.PathEscape(release.Artifact.Filename)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("macOS update download returned HTTP %d", resp.StatusCode)
	}
	size := release.Artifact.Size
	if resp.ContentLength >= 0 && resp.ContentLength != size {
		return errors.New("macOS update download size differs from the release metadata")
	}
	writer := &macUpdateProgress{dst: dst, total: size, emit: progress}
	written, err := io.Copy(writer, io.LimitReader(resp.Body, size+1))
	if err != nil {
		return err
	}
	if written != size {
		return errors.New("macOS update download size differs from the release metadata")
	}
	return nil
}

type macUpdateProgress struct {
	dst            io.Writer
	total, written int64
	emit           func(int64, int64)
}

func (p *macUpdateProgress) Write(data []byte) (int, error) {
	n, err := p.dst.Write(data)
	p.written += int64(n)
	p.emit(p.written, p.total)
	return n, err
}

type macUpdateInstaller struct {
	native  *updater.Updater
	version string
}

func (i *macUpdateInstaller) Check(ctx context.Context) (*updater.Release, error) {
	i.version = ""
	release, err := i.native.Check(ctx)
	if err == nil && release != nil {
		i.version = release.Version
	}
	return release, err
}

func (i *macUpdateInstaller) DownloadAndInstall(ctx context.Context) error {
	if err := i.native.DownloadAndInstall(ctx); err != nil {
		return err
	}
	if err := stageMacUpdate(ctx, i.native.DownloadedPath(), i.version); err != nil {
		removeStagedUpdate(i.native)
		return err
	}
	return nil
}

func (i *macUpdateInstaller) Restart(ctx context.Context) error {
	return i.native.Restart(ctx)
}

// stageMacUpdate is called after Wails has verified the DMG. Keep Wails'
// staged path so its restart helper can atomically replace the application.
func stageMacUpdate(ctx context.Context, dmg, version string) error {
	if dmg == "" {
		return errors.New("the macOS update did not download a disk image")
	}
	dir, err := os.MkdirTemp(filepath.Dir(dmg), "bundle-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	bundle := filepath.Join(dir, "VidButler.app")
	if err := copyMacUpdate(ctx, dmg, bundle); err != nil {
		return err
	}
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	for _, field := range []struct{ key, want string }{
		{"CFBundleIdentifier", "de.michifumi.vidbutler.go"},
		{"CFBundleVersion", version},
	} {
		out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", field.key, "raw", "-o", "-", plist).Output()
		if err != nil || strings.TrimSpace(string(out)) != field.want {
			return fmt.Errorf("the macOS update bundle has an unexpected %s", field.key)
		}
	}
	if out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", "--all-architectures", bundle).CombinedOutput(); err != nil {
		return fmt.Errorf("the macOS update bundle failed verification: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.Remove(dmg); err != nil {
		return err
	}
	return os.Rename(bundle, dmg)
}

func copyMacUpdate(ctx context.Context, dmg, bundle string) (err error) {
	mount, err := os.MkdirTemp("", "vidbutler-update-mount-")
	if err != nil {
		return err
	}
	defer os.Remove(mount)
	if out, err := exec.CommandContext(ctx, "/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-noautoopen", "-mountpoint", mount, dmg).CombinedOutput(); err != nil {
		return fmt.Errorf("could not mount the macOS update: %w: %s", err, strings.TrimSpace(string(out)))
	}
	defer func() {
		detachCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if out, detachErr := exec.CommandContext(detachCtx, "/usr/bin/hdiutil", "detach", mount).CombinedOutput(); detachErr != nil && err == nil {
			err = fmt.Errorf("could not detach the macOS update: %w: %s", detachErr, strings.TrimSpace(string(out)))
		}
	}()

	source := filepath.Join(mount, "VidButler.app")
	if info, err := os.Lstat(source); err != nil || !info.IsDir() {
		return errors.New("the macOS update does not contain VidButler.app")
	}
	if out, err := exec.CommandContext(ctx, "/usr/bin/ditto", source, bundle).CombinedOutput(); err != nil {
		return fmt.Errorf("could not stage the macOS update: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
