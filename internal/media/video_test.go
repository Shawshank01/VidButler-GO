package media

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProbeReencodeAndClip(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe", "yt-dlp"} {
		if _, e := exec.LookPath(tool); e != nil {
			t.Skip("requires " + tool)
		}
	}
	folder := t.TempDir()
	src := filepath.Join(folder, "sample.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=64x64:duration=2", "-f", "lavfi", "-i", "sine=duration=2", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+faststart", src)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	c := Context{Folder: folder}
	r := new(Runner)
	metadata, e := r.Probe(t.Context(), c, "sample.mp4")
	if e != nil || !json.Valid(metadata) {
		t.Fatal(e)
	}
	if _, e = r.Reencode(t.Context(), c, "sample.mp4"); e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { http.ServeFile(w, q, src) }))
	defer srv.Close()
	files, e := r.Fetch(t.Context(), c, "download_section", DownloadOptions{URL: srv.URL + "/sample.mp4", MediaType: "video", Start: "0.2", End: "1.2"})
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	metadata, e = r.Probe(t.Context(), c, files[0])
	if e != nil {
		t.Fatal(e)
	}
	var result struct{ Format struct{ Duration string } }
	if json.Unmarshal(metadata, &result) != nil || result.Format.Duration == "" {
		t.Fatal("clip has no duration")
	}
}
