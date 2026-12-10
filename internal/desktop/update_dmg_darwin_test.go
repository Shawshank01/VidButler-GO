package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStageMacUpdate(t *testing.T) {
	if os.Getenv("VIDBUTLER_NATIVE_SMOKE") != "1" {
		t.Skip("set VIDBUTLER_NATIVE_SMOKE=1 to mount a test DMG")
	}
	const version = "5.5.0"
	source := t.TempDir()
	app := filepath.Join(source, "VidButler.app")
	contents := filepath.Join(app, "Contents")
	bin := filepath.Join(contents, "MacOS")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	executable, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "VidButler"), executable, 0755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>de.michifumi.vidbutler.go</string>
<key>CFBundleExecutable</key><string>VidButler</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>` + version + `</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0644); err != nil {
		t.Fatal(err)
	}
	run := func(executable string, args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), executable, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", executable, err, out)
		}
	}
	run("/usr/bin/codesign", "--force", "--sign", "-", "--timestamp=none", app)
	dmg := filepath.Join(t.TempDir(), "VidButler.dmg")
	run("/usr/bin/hdiutil", "create", "-format", "UDZO", "-fs", "HFS+", "-srcfolder", source, dmg)
	if err := stageMacUpdate(t.Context(), dmg, "5.5.1"); err == nil || !strings.Contains(err.Error(), "CFBundleVersion") {
		t.Fatalf("mismatched update version: %v", err)
	}
	if err := stageMacUpdate(t.Context(), dmg, version); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dmg, "Contents", "MacOS", "VidButler")); err != nil || info.Mode()&0111 == 0 {
		t.Fatalf("staged bundle executable: %v, %v", info, err)
	}
}
