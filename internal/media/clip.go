package media

import (
	"context"
	"errors"
	"regexp"
	"runtime"
	"strings"
)

var errVideoEncoder = errors.New("VideoToolbox encoder unavailable")
var errAudioEncoder = errors.New("preferred AAC encoder unavailable")
var videoFailure = regexp.MustCompile(`(?i)(unknown encoder ['"]?(?:h264|hevc)_videotoolbox|(?:h264|hevc)_videotoolbox @ [^\]\n]+\] (?:cannot|could not|error|failed))`)
var audioFailure = regexp.MustCompile(`(?i)(unknown encoder ['"]?(?:aac_at|libfdk_aac)\b|unrecognized option ['"]?aac_at_mode\b|\b(?:aac_at|libfdk_aac) @ [^\]\n]+\].*(?:error|failed|could not|unable to initialize))`)

// Retain a bounded tail only to recognize recoverable encoder errors. Never return raw diagnostics.
type tailBuffer []byte

func (b *tailBuffer) Write(p []byte) (int, error) {
	const max = 8192
	n := len(p)
	if n >= max {
		*b = append((*b)[:0], p[n-max:]...)
	} else {
		if excess := len(*b) + n - max; excess > 0 {
			*b = append((*b)[:0], (*b)[excess:]...)
		}
		*b = append(*b, p...)
	}
	return n, nil
}
func clipBitrate(height int) string {
	for _, tier := range []struct {
		max     int
		bitrate string
	}{{480, "2500k"}, {720, "5000k"}, {1080, "8000k"}, {1440, "16000k"}, {2160, "24000k"}, {4320, "40000k"}} {
		if height > 0 && height <= tier.max {
			return tier.bitrate
		}
	}
	return "12000k"
}
func (r *Runner) clip(ctx context.Context, c Context, o DownloadOptions, base []string, reused *[]string) ([]string, error) {
	video := o.MediaType == "video"
	mac := runtime.GOOS == "darwin" && ((video && (o.Container == "" || o.Container == "mp4")) || (!video && o.Format == "m4a"))
	vt := mac && video
	at := mac
	for {
		output := []string{"-abort_on", "empty_output"}
		if video && (o.Container == "" || o.Container == "mp4") {
			height := o.Height
			if height == 0 {
				height = o.MaxHeight
			}
			output = append(output, "-b:v", clipBitrate(height))
		}
		if !video {
			output = append(output, "-vn")
		}
		if mac {
			if vt {
				output = append(output, "-c:v", "h264_videotoolbox", "-allow_sw", "1")
			} else if video {
				output = append(output, "-c:v", "libx264")
			}
			if at {
				output = append(output, "-c:a", "aac_at", "-aac_at_mode", "cvbr")
			} else {
				output = append(output, "-c:a", "aac")
			}
			output = append(output, "-b:a", "128k", "-f", "mp4")
		}
		args := append([]string{"--downloader-args", "ffmpeg_o:" + strings.Join(output, " ")}, base...)
		files, e := r.stageDownload(ctx, c, func(dir string) error { _, e := r.run(ctx, "yt-dlp", dir, args); return e }, nil, nil, reused)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		switch {
		case vt && errors.Is(e, errVideoEncoder):
			vt = false
		case at && errors.Is(e, errAudioEncoder):
			at = false
		default:
			return files, e
		}
	}
}
