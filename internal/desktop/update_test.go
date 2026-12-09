package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
)

func TestAppUpdateCheck(t *testing.T) {
	for _, tt := range []struct {
		name, current, tag   string
		status               int
		hasUpdate, wantError bool
	}{
		{name: "new stable", current: "5.4.9", tag: "v5.4.10", hasUpdate: true},
		{name: "same version", current: "5.4.10+build.2", tag: "v5.4.10"},
		{name: "older release", current: "6.0.0", tag: "v5.4.10"},
		{name: "prerelease to stable", current: "5.4.10-rc.1", tag: "v5.4.10", hasUpdate: true},
		{name: "invalid release", current: "5.4.9", tag: "latest", wantError: true},
		{name: "no public release", current: "5.4.9", status: http.StatusNotFound, wantError: true},
		{name: "API error", current: "5.4.9", status: http.StatusForbidden, wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/releases/latest" || r.Header.Get("Accept") != "application/vnd.github+json" {
					t.Errorf("release request: %s %v", r.URL, r.Header)
				}
				if tt.status != 0 {
					w.WriteHeader(tt.status)
					return
				}
				fmt.Fprintf(w, `{"tag_name":%q,"body":" Release notes "}`, tt.tag)
			}))
			defer server.Close()
			u := appUpdates{current: tt.current, client: server.Client(), endpoint: server.URL + "/releases/latest"}
			result := u.check(t.Context())
			if !result.Supported || result.HasUpdate != tt.hasUpdate || result.Error != tt.wantError ||
				result.InstallSupported || result.CurrentVersion != tt.current {
				t.Fatalf("check = %+v", result)
			}
			if tt.hasUpdate && (result.ReleaseURL != releasesPage+"/tag/"+tt.tag || result.ReleaseNotes != "Release notes") {
				t.Fatalf("available release = %+v", result)
			}
			if tt.wantError && (result.Message == "" || result.ReleaseURL != releasesPage) {
				t.Fatalf("failed check = %+v", result)
			}
		})
	}
}

func TestAppUpdateLaunchCheck(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		pkg                  packaging
		onLaunch, skipLaunch bool
		wantCheck            bool
	}{
		{name: "packaged without installer", pkg: packaging{installed: true}, onLaunch: true, wantCheck: true},
		{name: "launch opt-out", pkg: packaging{installed: true}, onLaunch: true, skipLaunch: true},
		{name: "manual check with launch opt-out", pkg: packaging{installed: true}, skipLaunch: true, wantCheck: true},
		{name: "Microsoft Store launch", pkg: packaging{installed: true, store: true}, onLaunch: true},
		{name: "development launch", onLaunch: true},
		{name: "development manual check", wantCheck: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			skip := ""
			if tt.skipLaunch {
				skip = "1"
			}
			t.Setenv("VIDBUTLER_SKIP_LAUNCH_UPDATE_CHECK", skip)
			var requested atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requested.Store(true)
				fmt.Fprint(w, `{"tag_name":"v5.5.0","body":"Release notes"}`)
			}))
			defer server.Close()
			d := Desktop{
				build:     BuildInfo{Version: "5.4.1"},
				packaging: tt.pkg,
				updates:   &appUpdates{current: "5.4.1", client: server.Client(), endpoint: server.URL},
			}
			result := d.CheckAppUpdate(t.Context(), tt.onLaunch)
			if requested.Load() != tt.wantCheck || result.Supported != tt.wantCheck || result.HasUpdate != tt.wantCheck ||
				result.InstallSupported || result.Error {
				t.Fatalf("check = %+v, request sent: %t", result, requested.Load())
			}
			if tt.wantCheck && (result.Version != "5.5.0" || result.ReleaseURL != releasesPage+"/tag/v5.5.0" || result.ReleaseNotes != "Release notes") {
				t.Fatalf("available release = %+v", result)
			}
		})
	}
}

type fakeInstaller struct {
	release   *updater.Release
	failure   error
	downloads int
	restarts  int
}

func (f *fakeInstaller) Check(context.Context) (*updater.Release, error) { return f.release, nil }
func (f *fakeInstaller) DownloadAndInstall(context.Context) error {
	f.downloads++
	return f.failure
}
func (f *fakeInstaller) Restart(context.Context) error {
	f.restarts++
	return nil
}

type blockingInstaller struct {
	fakeInstaller
	started chan struct{}
	release chan struct{}
}

func (i *blockingInstaller) DownloadAndInstall(ctx context.Context) error {
	close(i.started)
	select {
	case <-i.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestUpdateDownloadAndDeleteDataAreMutuallyExclusive(t *testing.T) {
	const version = "5.5.0"
	installer := &blockingInstaller{started: make(chan struct{}), release: make(chan struct{})}
	d := Desktop{core: backend.New(t.TempDir(), ""), updates: &appUpdates{installer: installer, offered: version}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, application.WindowKey, queryTestWindow{id: 1})
	d.updateCleanup.Lock()
	err := d.DownloadAppUpdate(ctx, version)
	d.updateCleanup.Unlock()
	if !errors.Is(err, errOperationBusy) {
		t.Fatal("download should wait for cleanup to finish", err)
	}
	done := make(chan error, 1)
	go func() { done <- d.DownloadAppUpdate(ctx, version) }()
	select {
	case <-installer.started:
	case <-ctx.Done():
		t.Fatal("download did not start")
	}
	result, err := d.DeleteData(ctx)
	if err != nil || result["ok"] != false || result["error"] == "" {
		t.Fatal("cleanup should report the update download as busy", result, err)
	}
	close(installer.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	d.clearWebData = true
	if err := d.DownloadAppUpdate(ctx, version); !errors.Is(err, errOperationBusy) {
		t.Fatal("download was allowed after cleanup", err)
	}
}

func TestAppUpdateInstallGates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v5.5.0"}`)
	}))
	defer server.Close()
	release := &updater.Release{
		Version: "5.5.0", Artifact: updater.Artifact{Filename: "VidButler-installer.exe"},
		Verification: &updater.Verification{SignatureAlgo: "ed25519", Signature: make([]byte, ed25519.SignatureSize)},
	}
	fake := &fakeInstaller{release: release}
	u := appUpdates{current: "5.4.1", artifact: ".exe", installer: fake, client: server.Client(), endpoint: server.URL}
	if result := u.check(t.Context()); !result.HasUpdate || result.InstallSupported {
		t.Fatalf("installer should open releases: %+v", result)
	}
	release.Artifact.Filename = "VidButler.exe"
	signature := release.Verification.Signature
	release.Verification.Signature = nil
	if result := u.check(t.Context()); !result.HasUpdate || result.InstallSupported {
		t.Fatalf("unsigned release should open releases: %+v", result)
	}
	release.Verification.Signature = signature
	release.Version = "5.4.9"
	if result := u.check(t.Context()); !result.HasUpdate || result.InstallSupported {
		t.Fatalf("older manifest should open releases: %+v", result)
	}
	release.Version = "5.5.0"
	if result := u.check(t.Context()); !result.InstallSupported || result.Downloaded || fake.downloads != 0 {
		t.Fatalf("signed update should await consent: %+v", result)
	}
	if err := u.restart(t.Context(), release.Version); err == nil || fake.restarts != 0 {
		t.Fatal("restart allowed before download")
	}
	if err := u.download(t.Context(), "5.4.9"); err == nil || fake.downloads != 0 {
		t.Fatal("download allowed for a different version")
	}
	fake.failure = errors.New("signature did not verify")
	if err := u.download(t.Context(), release.Version); err == nil {
		t.Fatal("verification failure was ignored")
	}
	if err := u.restart(t.Context(), release.Version); err == nil || fake.restarts != 0 {
		t.Fatal("restart allowed after verification failure")
	}
	fake.failure = nil
	if err := u.download(t.Context(), release.Version); err != nil {
		t.Fatal(err)
	}
	if result := u.check(t.Context()); !result.Downloaded || !result.InstallSupported {
		t.Fatalf("downloaded update was lost: %+v", result)
	}
	if err := u.restart(t.Context(), release.Version); err != nil || fake.restarts != 1 {
		t.Fatalf("restart: %v, calls: %d", err, fake.restarts)
	}
}

type silentUpdateHost struct{ updater.Host }

func (silentUpdateHost) Emit(string, ...any) bool { return false }

func TestAppUpdateSignedDownload(t *testing.T) {
	const artifact = "signed application payload"
	key, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(artifact))
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(signer, digest[:]))

	for _, contents := range []string{artifact, "modified payload"} {
		t.Run(contents, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/releases/latest":
					fmt.Fprint(w, `{"tag_name":"v5.5.0"}`)
				case "/manifest.json":
					fmt.Fprintf(w, `{"schemaVersion":1,"version":"5.5.0","artifacts":[{"url":"/artifact","filename":"VidButler.exe","signatureAlgo":"ed25519","signature":%q}]}`, signature)
				case "/artifact":
					fmt.Fprint(w, contents)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p, err := endpoint.New(endpoint.Config{URL: server.URL + "/manifest.json", HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			native := updater.New(silentUpdateHost{})
			t.Cleanup(func() { removeStagedUpdate(native) })
			u := appUpdates{current: "5.4.1", artifact: ".exe", installer: native, client: server.Client(), endpoint: server.URL + "/releases/latest"}
			if err := native.Init(updater.Config{CurrentVersion: u.current, Providers: []updater.Provider{p}, PublicKey: key}); err != nil {
				t.Fatal(err)
			}
			result := u.check(t.Context())
			if !result.InstallSupported {
				t.Fatalf("signed update not offered: %+v", result)
			}
			err = u.download(t.Context(), result.Version)
			if contents != artifact {
				if err == nil || native.DownloadedPath() != "" {
					t.Fatal("modified payload was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			staged := native.DownloadedPath()
			data, err := os.ReadFile(staged)
			if err != nil || string(data) != artifact {
				t.Fatalf("staged artifact: %q, %v", data, err)
			}
			removeStagedUpdate(native)
			if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging cleanup: %v", err)
			}
		})
	}
}
