package media

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	minClipVideoKbps = 500
	clipProbeTimeout = 15 * time.Second
)

var (
	errVideoEncoder     = errors.New("VideoToolbox encoder unavailable")
	errAudioEncoder     = errors.New("preferred AAC encoder unavailable")
	videoFailure        = regexp.MustCompile(`(?i)(unknown encoder ['"]?(?:h264|hevc)_videotoolbox|(?:h264|hevc)_videotoolbox @ [^\]\n]+\] (?:cannot|could not|error|failed))`)
	audioFailure        = regexp.MustCompile(`(?i)(unknown encoder ['"]?(?:aac_at|libfdk_aac)\b|unrecognized option ['"]?aac_at_mode\b|\b(?:aac_at|libfdk_aac) @ [^\]\n]+\].*(?:error|failed|could not|unable to initialize))`)
	efficientVideoCodec = regexp.MustCompile(`^(?i)(?:av0?1|vp0?9|hevc|hev1|hvc1)(?:$|[.\s_-])`)
)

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

type clipStreamInfo struct {
	Width, Height int
	VBR           float64
	VCodec        string
}

type ytdlpFormatInfo struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	VCodec string  `json:"vcodec"`
	ACodec string  `json:"acodec"`
	VBR    float64 `json:"vbr"`
	TBR    float64 `json:"tbr"`
	ABR    float64 `json:"abr"`
}

type ytdlpProbeOutput struct {
	ytdlpFormatInfo
	RequestedFormats []ytdlpFormatInfo `json:"requested_formats"`
}

func clipBitrateKbps(height int) int {
	if height <= 0 {
		return 12000
	}
	for _, tier := range []struct {
		max, kbps int
	}{{480, 2500}, {720, 5000}, {1080, 8000}, {1440, 16000}, {2160, 24000}} {
		if height <= tier.max {
			return tier.kbps
		}
	}
	return 40000
}

func clipBitrate(height int) string {
	return strconv.Itoa(clipBitrateKbps(height)) + "k"
}

func clipVideoBitrate(requestedHeight int, probed *clipStreamInfo) string {
	effectiveHeight := requestedHeight
	if probed != nil && probed.Height > 0 {
		if probed.Width > 0 {
			effectiveHeight = min(probed.Width, probed.Height)
		} else {
			effectiveHeight = probed.Height
		}
	}
	tierKbps := clipBitrateKbps(effectiveHeight)
	if probed != nil && probed.VBR > 0 && !math.IsNaN(probed.VBR) && !math.IsInf(probed.VBR, 0) {
		factor := 1.25
		if efficientVideoCodec.MatchString(probed.VCodec) {
			factor = 1.5
		}
		target := min(tierKbps, max(minClipVideoKbps, int(math.Round(probed.VBR*factor))))
		return strconv.Itoa(target) + "k"
	}
	return strconv.Itoa(tierKbps) + "k"
}

func extractClipStreamInfo(data []byte) *clipStreamInfo {
	var out ytdlpProbeOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	var videoStream *ytdlpFormatInfo
	for i := range out.RequestedFormats {
		f := &out.RequestedFormats[i]
		if (f.VCodec != "" && f.VCodec != "none") || (f.Height > 0 && f.VCodec != "none") {
			videoStream = f
			break
		}
	}
	if videoStream == nil {
		if out.VCodec == "none" {
			return nil
		}
		videoStream = &out.ytdlpFormatInfo
	}
	width := videoStream.Width
	if width <= 0 {
		width = out.Width
	}
	height := videoStream.Height
	if height <= 0 {
		height = out.Height
	}
	vcodec := videoStream.VCodec
	if vcodec == "" || vcodec == "none" {
		if out.VCodec != "" && out.VCodec != "none" {
			vcodec = out.VCodec
		} else {
			vcodec = ""
		}
	}
	vbr := videoStream.VBR
	if vbr <= 0 {
		vbr = out.VBR
	}
	if vbr <= 0 && videoStream.TBR > 0 {
		if videoStream.ACodec == "none" {
			vbr = videoStream.TBR
		} else {
			audio := videoStream.ABR
			if audio <= 0 {
				audio = 128
			}
			if videoStream.TBR > audio+128 {
				vbr = videoStream.TBR - audio
			}
		}
	}
	if width <= 0 && height <= 0 && vbr <= 0 && vcodec == "" {
		return nil
	}
	return &clipStreamInfo{Width: width, Height: height, VBR: vbr, VCodec: vcodec}
}

func extractFormatSelectionArgs(args []string) []string {
	var selected []string
	for i := 0; i < len(args); i++ {
		if (args[i] == "-f" || args[i] == "--format-sort") && i+1 < len(args) {
			selected = append(selected, args[i], args[i+1])
			i++
		}
	}
	return selected
}

func (r *Runner) probeClipStream(ctx context.Context, c Context, o DownloadOptions, base []string) *clipStreamInfo {
	if ctx.Err() != nil {
		return nil
	}
	probeArgs, err := c.options()
	if err != nil {
		return nil
	}
	probeArgs = append(probeArgs, "--playlist-items", "1", "--skip-download", "-j", "--no-warnings")
	probeArgs = append(probeArgs, extractFormatSelectionArgs(base)...)
	probeArgs = append(probeArgs, "--", o.URL)

	probeCtx, cancel := context.WithTimeout(ctx, clipProbeTimeout)
	defer cancel()
	data, err := r.run(probeCtx, "yt-dlp", "", probeArgs)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			if info := extractClipStreamInfo([]byte(line)); info != nil {
				return info
			}
		}
	}
	return nil
}

func (r *Runner) clip(ctx context.Context, c Context, o DownloadOptions, base []string, reused *[]string) ([]string, error) {
	video := o.MediaType == "video"
	mp4Video := video && (o.Container == "" || o.Container == "mp4")
	var targetBitrate string
	if mp4Video {
		probed := r.probeClipStream(ctx, c, o, base)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		height := o.Height
		if height == 0 {
			height = o.MaxHeight
		}
		targetBitrate = clipVideoBitrate(height, probed)
	}
	mac := runtime.GOOS == "darwin" && (mp4Video || (!video && o.Format == "m4a"))
	vt := mac && video
	at := mac
	if mac && video && !slices.Contains(base, "--remux-video") {
		// The macOS downloader writes an MP4 intermediate regardless of the source extension.
		base = slices.Insert(base, len(base)-2, "--remux-video", "mp4")
	}
	for {
		output := []string{"-abort_on", "empty_output"}
		if mp4Video {
			output = append(output, "-b:v", targetBitrate)
		}
		if !video {
			output = append(output, "-vn")
		}
		if mac {
			if vt {
				output = append(output, "-c:v", "h264_videotoolbox", "-allow_sw", "1")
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
		var message string
		switch {
		case vt && errors.Is(e, errVideoEncoder):
			vt = false
			message = "VideoToolbox could not encode this clip. Retrying with FFmpeg’s default encoder…"
		case at && errors.Is(e, errAudioEncoder):
			at = false
			message = "AudioToolbox could not encode this clip. Retrying with FFmpeg’s native AAC encoder…"
		case errors.Is(e, errNoOutput):
			return nil, &diagnosticError{tool: "yt-dlp", detail: "No clip was saved. Check that both timestamps are within the source duration.", cause: e}
		default:
			return files, e
		}
		if r.OnProgress != nil {
			r.OnProgress(message)
		}
	}
}
