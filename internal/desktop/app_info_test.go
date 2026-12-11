package desktop

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
)

func TestBundledToolVersions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	bundle, system := t.TempDir(), t.TempDir()
	t.Setenv("PATH", system)
	writeTool := func(dir, name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeTool(bundle, "ffmpeg", `[ "$1" = -version ] && printf 'ffmpeg version 9.0.2 Build info\nCopyright line\n'`)
	writeTool(bundle, "ffprobe", `[ "$1" = -version ] && printf 'ffprobe version 9.0.2 Build info\n'`)
	writeTool(system, "yt-dlp", `printf '2026.10.26\n'`)
	versions := bundledToolVersions(t.Context(), bundle)
	if len(versions) != 2 || versions["ffmpeg"] != "9.0.2" || versions["ffprobe"] != "9.0.2" {
		t.Fatalf("bundled versions = %v", versions)
	}
}

func TestGetAppInfoUsesPinnedBundledTools(t *testing.T) {
	pinned := map[string]string{
		"yt-dlp":  "2026.12.06",
		"ffmpeg":  "9.1",
		"ffprobe": "9.1",
		"deno":    "2.9.9",
	}
	d := &Desktop{
		core:  backend.New(t.TempDir(), ""),
		build: BuildInfo{Name: "VidButler", Version: "6.0.2", Developer: "Michifumi", BundledTools: maps.Clone(pinned)},
	}
	info := d.GetAppInfo(t.Context())
	if !maps.Equal(info.BundledTools, pinned) {
		t.Fatalf("GetAppInfo().BundledTools = %v, want %v", info.BundledTools, pinned)
	}
	info.BundledTools["yt-dlp"] = "mutated"
	if d.build.BundledTools["yt-dlp"] != "2026.12.06" {
		t.Fatalf("BuildInfo.BundledTools was mutated: %v", d.build.BundledTools)
	}
}

func TestGetAppInfoFallsBackToToolsDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	bundle := t.TempDir()
	if err := os.WriteFile(filepath.Join(bundle, "deno"), []byte("#!/bin/sh\nprintf 'deno 2.9.9 (stable)\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	d := &Desktop{
		core:  backend.New(t.TempDir(), bundle),
		build: BuildInfo{Name: "VidButler", Version: "6.0.2", Developer: "Michifumi"},
	}
	info := d.GetAppInfo(t.Context())
	if len(info.BundledTools) != 1 || info.BundledTools["deno"] != "2.9.9" {
		t.Fatalf("GetAppInfo() fallback = %v", info.BundledTools)
	}
}

func TestMacBundlePackaging(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("tests runtime detection on macOS")
	}
	for _, name := range []string{"VidButler.app", "VidButler.dev.app"} {
		t.Run(name, func(t *testing.T) {
			contents := filepath.Join(t.TempDir(), name, "Contents")
			if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(contents, "Info.plist"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			pkg := detectPackaging(filepath.Join(contents, "MacOS", "VidButler"), false)
			if pkg.installed != (name == "VidButler.app") || pkg.store || (pkg.artifact == ".dmg") != pkg.installed {
				t.Fatalf("packaging = %+v", pkg)
			}
		})
	}
}
