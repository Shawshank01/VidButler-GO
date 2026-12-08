package ai

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

// summarizedResult carries display metadata for a tool whose model-facing result
// already has an established shape.
type summarizedResult struct {
	data    any
	summary fields
}

func splitToolResult(name string, result any) (any, fields) {
	switch v := result.(type) {
	case summarizedResult:
		return v.data, v.summary
	case string:
		if name != "get_video_transcript" {
			return result, fields{"message": v}
		}
	case []string:
		return result, fields{"files": v}
	case media.FormatListing:
		return result, fields{"output": v.Table}
	case media.Info:
		return result, fields{"title": v.Title}
	case []media.Track:
		languages := make(map[string]struct{}, len(v))
		for _, track := range v {
			code := strings.TrimSuffix(strings.ToLower(track.Code), "-orig")
			languages[code] = struct{}{}
		}
		return result, fields{"subtitle_count": len(languages)}
	case media.DeleteResult:
		return result, fields{"deleted_count": len(v.Deleted), "skipped_count": len(v.Skipped)}
	case media.DownloadResult:
		return result, fields{"files": v.Files, "existing_files": v.Existing}
	case media.ConversionResult:
		return result, fields{"file": v.File, "files": v.Files, "message": v.Message,
			"temporary_files": v.Temporary, "existing_files": v.Existing}
	}
	return result, fields{}
}

func localMediaSummary(file string, data json.RawMessage) string {
	var probe struct {
		Streams []struct {
			Codec         string `json:"codec_name"`
			Type          string `json:"codec_type"`
			Width, Height int
		}
	}
	if json.Unmarshal(data, &probe) != nil {
		return file
	}
	var parts []string
	shown := map[string]bool{}
	for _, stream := range probe.Streams {
		if shown[stream.Type] || (stream.Type != "video" && stream.Type != "audio") {
			continue
		}
		shown[stream.Type] = true
		if stream.Type == "video" && stream.Width > 0 && stream.Height > 0 {
			parts = append(parts, fmt.Sprintf("%d×%d", stream.Width, stream.Height))
		}
		if stream.Codec != "" {
			parts = append(parts, stream.Codec)
		}
	}
	if len(parts) == 0 {
		return file
	}
	return strings.Join(parts, " · ")
}
