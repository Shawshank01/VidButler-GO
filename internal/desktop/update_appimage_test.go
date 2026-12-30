package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
)

// Exercise the real Wails endpoint and staging code without restarting the test host.
type linuxEndpoint struct {
	*endpoint.Provider
	arch string
}

func (p linuxEndpoint) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	req.Platform, req.Arch = "linux", p.arch
	return p.Provider.Check(ctx, req)
}

func TestAppImageUpdate(t *testing.T) {
	key, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ arch, mode string }{
		{"amd64", "valid"}, {"arm64", "valid"}, {"386", "unsupported"},
		{"amd64", "missing"}, {"amd64", "unsigned"}, {"amd64", "invalid signature"},
		{"arm64", "tampered"}, {"amd64", "missing digest"},
	} {
		t.Run(tc.arch+"/"+tc.mode, func(t *testing.T) {
			artifact := func(arch, label string) string {
				digest := sha256.Sum256([]byte(arch))
				sig := ed25519.Sign(signer, digest[:])
				if tc.mode == "invalid signature" {
					sig[0] ^= 1
				}
				if tc.mode == "unsigned" {
					sig = nil
				}
				hash := base64.StdEncoding.EncodeToString(digest[:])
				if tc.mode == "missing digest" {
					hash = ""
				}
				return fmt.Sprintf(`{"platform":"linux","arch":%q,"url":"/%s","filename":"VidButler-linux-%s-6.2.0.AppImage","filetype":"appimage","size":5,"digestAlgo":"sha256","digest":%q,"signatureAlgo":"ed25519","signature":%q}`, arch, arch, label, hash, base64.StdEncoding.EncodeToString(sig))
			}
			manifest := `{"schemaVersion":1,"version":"6.2.0","artifacts":[` + artifact("amd64", "x64") + "," + artifact("arm64", "arm64") + "]}"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/latest":
					fmt.Fprint(w, `{"tag_name":"v6.2.0"}`)
				case "/vidbutler-update.json":
					if tc.mode == "missing" {
						http.NotFound(w, r)
						return
					}
					fmt.Fprint(w, manifest)
				case "/amd64", "/arm64":
					if tc.mode == "tampered" {
						fmt.Fprint(w, "wrong")
						return
					}
					fmt.Fprint(w, r.URL.Path[1:])
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p, err := endpoint.New(endpoint.Config{URL: server.URL + "/vidbutler-update.json", HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			native := updater.New(silentUpdateHost{})
			defer removeStagedUpdate(native)
			u := appUpdates{current: "6.1.0", artifact: ".appimage", installer: native, client: server.Client(), endpoint: server.URL + "/latest"}
			if err := native.Init(updater.Config{CurrentVersion: u.current, Providers: []updater.Provider{linuxEndpoint{p, tc.arch}}, PublicKey: key}); err != nil {
				t.Fatal(err)
			}
			result := u.check(t.Context())
			offer := tc.mode == "valid" || tc.mode == "invalid signature" || tc.mode == "tampered"
			if !result.HasUpdate || result.ReleaseURL != releasesPage+"/tag/v6.2.0" || result.InstallSupported != offer {
				t.Fatalf("unexpected offer: %+v", result)
			}
			if !offer {
				return
			}
			err = u.download(t.Context(), result.Version)
			if tc.mode != "valid" {
				if err == nil || native.DownloadedPath() != "" {
					t.Fatal("invalid update was staged")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(native.DownloadedPath()); err != nil || string(data) != tc.arch {
				t.Fatalf("staged %q: %v", data, err)
			}
		})
	}
}
