package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadBuildInfoIncludesPinnedToolVersions(t *testing.T) {
	info, err := loadBuildInfo()
	if err != nil {
		t.Fatalf("loadBuildInfo() error = %v", err)
	}
	if info.Version == "" || info.Name == "" || info.Developer == "" {
		t.Fatalf("unexpected build metadata: %+v", info)
	}
	raw, err := os.ReadFile(filepath.Join("build", "release", "tool-versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pins struct {
		YtDlp  string `json:"yt-dlp"`
		FFmpeg string `json:"ffmpeg"`
		Deno   string `json:"deno"`
	}
	if err := json.Unmarshal(raw, &pins); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"yt-dlp":  pins.YtDlp,
		"ffmpeg":  pins.FFmpeg,
		"ffprobe": pins.FFmpeg,
		"deno":    pins.Deno,
	}
	if !maps.Equal(info.BundledTools, want) {
		t.Fatalf("BundledTools = %v, want %v", info.BundledTools, want)
	}
}
