package media

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassicReencodeCoverFormats(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("requires " + tool)
		}
	}
	for _, tc := range []struct {
		container, videoEncoder, coverExt, coverCodec string
	}{
		{"flv", "flv", ".webp", "mjpeg"},
		{"wmv", "wmv2", ".png", "png"},
		{"mp4", "libx264", ".jpeg", "mjpeg"},
	} {
		t.Run(tc.container, func(t *testing.T) {
			folder := t.TempDir()
			name := "sample." + tc.container
			coverName := "sample" + tc.coverExt
			ffmpeg := func(args ...string) {
				t.Helper()
				cmd := exec.Command("ffmpeg", append([]string{"-v", "error", "-f", "lavfi", "-i", "color=size=64x64:duration=1"}, args...)...)
				if data, err := cmd.CombinedOutput(); err != nil {
					t.Fatal(string(data), err)
				}
			}
			ffmpeg("-c:v", tc.videoEncoder, filepath.Join(folder, name))
			coverPath := filepath.Join(folder, coverName)
			if tc.coverExt == ".webp" {
				cover, err := hex.DecodeString("524946463c000000574542505650382030000000d001009d012a1000100002003425a00274ba01f80003b000fef0e8f7ff20b96175c8d7ff203fe407fc80fff8f2000000")
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(coverPath, cover, 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				ffmpeg("-frames:v", "1", coverPath)
			}
			r := new(Runner)
			c := Context{Folder: folder}
			if _, err := r.probeFile(t.Context(), c, name); err != nil {
				t.Fatal(err)
			}
			output, cover, err := r.reencode(t.Context(), c, name, true, nil)
			if err != nil || output != "sample.mp4" || cover == nil || cover.Name() != coverName {
				t.Fatal(output, cover, err)
			}
			data, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name:stream_disposition=attached_pic", "-of", "json", filepath.Join(folder, output)).Output()
			var probe struct {
				Streams []struct {
					Codec       string `json:"codec_name"`
					Disposition struct {
						Attached int `json:"attached_pic"`
					}
				}
			}
			if err != nil || json.Unmarshal(data, &probe) != nil || len(probe.Streams) != 2 ||
				probe.Streams[0].Codec != "h264" || probe.Streams[1].Codec != tc.coverCodec || probe.Streams[1].Disposition.Attached != 1 {
				t.Fatal(string(data), err)
			}
		})
	}
}

func TestResolutionMerge(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe", "yt-dlp"} {
		if _, e := exec.LookPath(tool); e != nil {
			t.Skip("requires " + tool)
		}
	}
	folder := t.TempDir()
	for _, args := range [][]string{
		{"color=size=320x240:duration=1", "-c:v", "libvpx-vp9", "video.webm"},
		{"sine=duration=1", "-c:a", "pcm_mulaw", "audio.wav"},
	} {
		cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", args[0], args[1], args[2], filepath.Join(folder, args[3]))
		if data, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(string(data), e)
		}
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(folder)))
	defer srv.Close()
	info := `{"id":"fixture","title":"sample","extractor":"generic","extractor_key":"Generic","webpage_url":"` + srv.URL + `","formats":[{"url":"` + srv.URL + `/video.webm","format_id":"v","vcodec":"vp9","acodec":"none","height":240,"ext":"webm"},{"url":"` + srv.URL + `/audio.wav","format_id":"a","vcodec":"none","acodec":"pcm_mulaw","ext":"wav"}]}`
	file := filepath.Join(folder, "info.json")
	if err := os.WriteFile(file, []byte(info), 0600); err != nil {
		t.Fatal(err)
	}
	o := DownloadOptions{URL: srv.URL, Height: 360}
	args, err := o.flags("download_video", Context{})
	if err != nil {
		t.Fatal(err)
	}
	args = append(args[:len(args)-2], "--load-info-json", file)
	files, err := new(Runner).stageYTDLP(t.Context(), Context{Folder: t.TempDir()}, args, nil)
	if err != nil || len(files) != 1 || !strings.HasSuffix(files[0], "[240p].mkv") {
		t.Fatalf("files=%v err=%v", files, err)
	}
	for _, strict := range []DownloadOptions{{URL: srv.URL, Height: 360, ExactHeight: true}, {URL: srv.URL, Height: 144}, {URL: srv.URL, Height: 360, Container: "mp4"}} {
		args, err := strict.flags("download_video", Context{})
		if err != nil {
			t.Fatal(err)
		}
		args = append(args[:len(args)-2], "--load-info-json", file)
		if files, err := new(Runner).stageYTDLP(t.Context(), Context{Folder: t.TempDir()}, args, nil); err == nil || len(files) != 0 {
			t.Fatalf("unexpected output for %+v: %v", strict, files)
		}
	}
}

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
	metadata, e := r.probeFile(t.Context(), c, "sample.mp4")
	if e != nil || !json.Valid(metadata) {
		t.Fatal(e)
	}
	if _, e = r.ReencodeConversion(t.Context(), c, "sample.mp4"); e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { http.ServeFile(w, q, src) }))
	defer srv.Close()
	files, e := r.fetch(t.Context(), c, "download_section", DownloadOptions{URL: srv.URL + "/sample.mp4", MediaType: "video", Start: "0.2", End: "1.2"}, nil)
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	metadata, e = r.probeFile(t.Context(), c, files[0])
	if e != nil {
		t.Fatal(e)
	}
	var result struct{ Format struct{ Duration string } }
	if json.Unmarshal(metadata, &result) != nil || result.Format.Duration == "" {
		t.Fatal("clip has no duration")
	}
	t.Run("WebM re-encodes MP4 streams", func(t *testing.T) {
		encoders, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
		if err != nil || !strings.Contains(string(encoders), "libvpx-vp9") || !strings.Contains(string(encoders), "libopus") {
			t.Skip("requires VP9 and Opus encoders")
		}
		files, err := r.fetch(t.Context(), c, "download_section", DownloadOptions{
			URL: srv.URL + "/sample.mp4", MediaType: "video", Container: "webm", Start: "0.2", End: "1.2",
		}, nil)
		if err != nil || len(files) != 1 || filepath.Ext(files[0]) != ".webm" {
			t.Fatal(files, err)
		}
		info, err := r.LocalInfo(t.Context(), c, files[0])
		video, audio := info.Video["codec"], info.Audio["codec"]
		if err != nil || (video != "vp8" && video != "vp9" && video != "av1") || (audio != "opus" && audio != "vorbis") {
			t.Fatal(info, err)
		}
	})
}
