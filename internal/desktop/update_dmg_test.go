package desktop

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

func TestMacUpdateSignedDMG(t *testing.T) {
	const artifact = "signed disk image"
	key, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(artifact))
	for _, tt := range []struct {
		name, body, payload string
		valid               bool
	}{
		{name: "signed DMG", body: "signed", payload: artifact, valid: true},
		{name: "tampered download", body: "signed", payload: "other disk image!"},
		{name: "unsigned release", body: "unsigned", payload: artifact},
		{name: "wrong signature", body: "bad signature", payload: artifact},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const version = "5.5.0"
			const filename = "VidButler-mac-arm64-" + version + ".dmg"
			body := "Release notes"
			if tt.body != "unsigned" {
				signature := ed25519.Sign(signer, digest[:])
				if tt.body == "bad signature" {
					signature[0] ^= 1
				}
				manifest, err := json.Marshal(macUpdateManifest{Version: version, Artifacts: map[string]macUpdateArtifact{
					"arm64": {Size: int64(len(artifact)), Digest: digest[:], Signature: signature},
				}})
				if err != nil {
					t.Fatal(err)
				}
				body = macUpdateMarker + string(manifest) + macUpdateEnd + "\n\n" + body
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/latest":
					_ = json.NewEncoder(w).Encode(githubRelease{Tag: "v" + version, Body: body})
				case "/download/v" + version + "/" + filename:
					fmt.Fprint(w, tt.payload)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p := &macUpdateProvider{key: key, client: server.Client(), endpoint: server.URL + "/latest", downloads: server.URL + "/download/"}
			// Wails verifies the bytes before the macOS installer mounts the DMG.
			native := updater.New(silentUpdateHost{})
			t.Cleanup(func() { removeStagedUpdate(native) })
			u := appUpdates{current: "5.4.1", artifact: ".dmg", installer: native, client: server.Client(), endpoint: p.endpoint}
			if err := native.Init(updater.Config{CurrentVersion: u.current, Platform: "darwin", Arch: "arm64", Providers: []updater.Provider{p}, PublicKey: key}); err != nil {
				t.Fatal(err)
			}
			result := u.check(t.Context())
			offered := tt.body == "signed"
			if !result.HasUpdate || result.InstallSupported != offered || result.ReleaseNotes != "Release notes" {
				t.Fatalf("update check: %+v", result)
			}
			if !offered {
				return
			}
			err := u.download(t.Context(), version)
			staged := native.DownloadedPath()
			if !tt.valid {
				if err == nil || staged != "" {
					t.Fatalf("modified image was staged: %q, %v", staged, err)
				}
				return
			}
			if err != nil || filepath.Base(staged) != filename {
				t.Fatalf("staged DMG: %q, %v", staged, err)
			}
			if contents, err := os.ReadFile(staged); err != nil || string(contents) != artifact {
				t.Fatalf("DMG contents: %q, %v", contents, err)
			}
		})
	}
}
