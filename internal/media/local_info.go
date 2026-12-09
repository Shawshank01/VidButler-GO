package media

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

func displayDuration(duration float64) string {
	total := int64(duration)
	if total >= 3600 {
		return fmt.Sprintf("%02d:%02d:%02d", total/3600, total/60%60, total%60)
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

type LocalInfo struct {
	OK              bool             `json:"ok"`
	File            string           `json:"file"`
	Format          *string          `json:"format"`
	Duration        *string          `json:"duration"`
	DurationSeconds *float64         `json:"duration_seconds"`
	SizeMB          *float64         `json:"size_mb"`
	BitRate         *float64         `json:"bit_rate_kbps"`
	Video           map[string]any   `json:"video"`
	Audio           map[string]any   `json:"audio"`
	VideoStreams    []map[string]any `json:"video_streams,omitempty"`
	AudioStreams    []map[string]any `json:"audio_streams,omitempty"`
	SubtitleStreams []map[string]any `json:"subtitle_streams,omitempty"`
}

type probeStream struct {
	Type        string `json:"codec_type"`
	Codec       string `json:"codec_name"`
	Width       *int
	Height      *int
	Channels    *int
	Aspect      string `json:"display_aspect_ratio"`
	AverageRate string `json:"avg_frame_rate"`
	FrameRate   string `json:"r_frame_rate"`
	PixelFormat string `json:"pix_fmt"`
	BitRate     string `json:"bit_rate"`
	Layout      string `json:"channel_layout"`
	SampleRate  string `json:"sample_rate"`
	Tags        struct{ Language, Title string }
	Disposition struct {
		Attached int `json:"attached_pic"`
		Still    int `json:"still_image"`
		Forced   int
		Default  int
	}
}

func (r *Runner) LocalInfo(ctx context.Context, c Context, hint string) (LocalInfo, error) {
	file, err := resolveMediaFile(c.Folder, hint)
	if err != nil {
		return LocalInfo{}, err
	}
	data, err := r.probeFile(ctx, c, file)
	if err != nil {
		return LocalInfo{}, err
	}
	var probe struct {
		Streams []probeStream
		Format  struct {
			Name           string `json:"format_name"`
			BitRate        string `json:"bit_rate"`
			Duration, Size string
		}
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return LocalInfo{}, err
	}
	info := LocalInfo{
		OK: true, File: file, Format: optionalText(probe.Format.Name),
		SizeMB:  roundedNumber(probe.Format.Size, 1<<20, 10),
		BitRate: roundedNumber(probe.Format.BitRate, 1000, 1),
	}
	if duration, err := strconv.ParseFloat(probe.Format.Duration, 64); err == nil && duration >= 0 && duration < math.MaxInt64 {
		display := displayDuration(math.Round(duration))
		info.Duration = &display
		if duration > 0 {
			seconds := math.Round(duration*100) / 100
			info.DurationSeconds = &seconds
		}
	}
	for _, stream := range probe.Streams {
		codec := stream.Codec
		if codec == "" {
			codec = "unknown"
		}
		switch stream.Type {
		case "video":
			var resolution *string
			if stream.Width != nil && stream.Height != nil && *stream.Width > 0 && *stream.Height > 0 {
				text := fmt.Sprintf("%dx%d", *stream.Width, *stream.Height)
				resolution = &text
			}
			video := map[string]any{
				"codec": codec, "width": stream.Width, "height": stream.Height, "resolution": resolution,
				"aspect_ratio": optionalText(stream.Aspect), "pixel_format": optionalText(stream.PixelFormat),
				"fps": frameRate(stream), "bit_rate_kbps": roundedNumber(stream.BitRate, 1000, 1),
			}
			if stream.Disposition.Attached == 1 || stream.Disposition.Still == 1 {
				video["is_attached_pic"] = true
			}
			if info.Video == nil || info.Video["is_attached_pic"] == true && video["is_attached_pic"] == nil {
				info.Video = video
			}
			info.VideoStreams = append(info.VideoStreams, video)
		case "audio":
			audio := map[string]any{
				"codec": codec, "channels": stream.Channels, "channel_layout": optionalText(stream.Layout),
				"sample_rate_hz": roundedNumber(stream.SampleRate, 1, 1), "bit_rate_kbps": roundedNumber(stream.BitRate, 1000, 1),
				"language": optionalText(stream.Tags.Language), "title": optionalText(stream.Tags.Title),
			}
			if info.Audio == nil {
				info.Audio = audio
			}
			info.AudioStreams = append(info.AudioStreams, audio)
		case "subtitle":
			info.SubtitleStreams = append(info.SubtitleStreams, map[string]any{
				"codec": codec, "language": optionalText(stream.Tags.Language), "title": optionalText(stream.Tags.Title),
				"is_forced": stream.Disposition.Forced == 1, "is_default": stream.Disposition.Default == 1,
			})
		}
	}
	if len(info.VideoStreams) == 1 {
		info.VideoStreams = nil
	}
	if len(info.AudioStreams) == 1 {
		info.AudioStreams = nil
	}
	return info, nil
}

func optionalText(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func roundedNumber(value string, divisor, precision float64) *float64 {
	number, err := strconv.ParseFloat(value, 64)
	rounded := math.Round(number/divisor*precision) / precision
	if err != nil || math.IsNaN(rounded) || math.IsInf(rounded, 0) {
		return nil
	}
	return &rounded
}

func frameRate(stream probeStream) *float64 {
	rate := stream.AverageRate
	if rate == "" || rate == "0/0" {
		rate = stream.FrameRate
	}
	num, den, _ := strings.Cut(rate, "/")
	numerator, numErr := strconv.ParseInt(num, 10, 64)
	divisor, denErr := strconv.ParseInt(den, 10, 64)
	if numErr != nil || denErr != nil || numerator <= 0 || divisor <= 0 {
		return nil
	}
	fps := math.Round(float64(numerator)/float64(divisor)*100) / 100
	return &fps
}
