package media

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func probeFixture(t *testing.T, script string) (*Runner, Context) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable shell fixture")
	}
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "ffprobe"), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "clip.mp4"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return &Runner{ToolsDir: tools}, Context{Folder: folder}
}

func TestLocalInfoNullableTiming(t *testing.T) {
	r, c := probeFixture(t, `printf '%s\n' "$VIDBUTLER_TEST_PROBE_JSON"`)
	for _, tt := range []struct {
		name, probeJSON                string
		duration, durationSeconds, fps string
	}{
		{
			"zero timing",
			`{"format":{"duration":"0.000000"},"streams":[{"codec_type":"video","avg_frame_rate":"0/1","r_frame_rate":"30/1"}]}`,
			"00:00", "null", "null",
		},
		{
			"fallback frame rate",
			`{"format":{"duration":"1.234"},"streams":[{"codec_type":"video","avg_frame_rate":"0/0","r_frame_rate":"30000/1001"}]}`,
			"00:01", "1.23", "29.97",
		},
		{
			"short measured duration",
			`{"format":{"duration":"0.001"},"streams":[{"codec_type":"video","avg_frame_rate":"24/1"}]}`,
			"00:00", "0", "24",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("VIDBUTLER_TEST_PROBE_JSON", tt.probeJSON)
			info, err := r.LocalInfo(t.Context(), c, "clip.mp4")
			if err != nil {
				t.Fatal(err)
			}
			durationJSON, err := json.Marshal(info.DurationSeconds)
			if err != nil {
				t.Fatal(err)
			}
			fpsJSON, err := json.Marshal(info.Video["fps"])
			if err != nil {
				t.Fatal(err)
			}
			if info.Duration == nil || *info.Duration != tt.duration ||
				string(durationJSON) != tt.durationSeconds || string(fpsJSON) != tt.fps {
				t.Fatalf("unexpected timing: duration %v, duration_seconds %s, fps %s", info.Duration, durationJSON, fpsJSON)
			}
		})
	}
}

func TestFFprobeTimeout(t *testing.T) {
	r, c := probeFixture(t, `exec sleep 60`)
	t.Run("shorter caller deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if _, err := r.probeFile(ctx, c, "clip.mp4"); err != context.DeadlineExceeded {
			t.Fatalf("expected the caller deadline, got %v", err)
		}
	})
	t.Run("ffprobe deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		_, err := r.probeFile(ctx, c, "clip.mp4")
		if !errors.Is(err, context.DeadlineExceeded) || Diagnostic(err) != "ffprobe timed out after 15 seconds." {
			t.Fatalf("expected ffprobe timeout, got %v", err)
		}
	})
}
