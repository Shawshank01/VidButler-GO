package ai

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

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
	case media.SubtitleListing:
		return result, fields{"subtitle_count": len(v.Subtitles)}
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

func playlistReceipt(download media.DownloadResult) string {
	message := "Playlist download complete."
	if items := download.ConfirmedPlaylist.Items; len(items) > 0 {
		tracks := make([]string, len(items))
		for i, index := range items {
			tracks[i] = fmt.Sprint(index)
		}
		if len(items) == 1 {
			message = "Playlist download complete for track " + tracks[0] + "."
		} else {
			message = "Playlist download complete for tracks " + strings.Join(tracks, ", ") + "."
		}
	}
	return message
}

func localMediaSummary(info media.LocalInfo) string {
	var parts []string
	width, _ := info.Video["width"].(*int)
	height, _ := info.Video["height"].(*int)
	if width != nil && *width > 0 && height != nil && *height > 0 {
		parts = append(parts, fmt.Sprintf("%d×%d", *width, *height))
	}
	for _, stream := range []map[string]any{info.Video, info.Audio} {
		if codec, _ := stream["codec"].(string); codec != "" {
			parts = append(parts, codec)
		}
	}
	if len(parts) == 0 {
		return info.File
	}
	return strings.Join(parts, " · ")
}

// Preserve JSON and as much of the result as will fit in provider history.
func shapeResult(data []byte, limit int) []byte {
	if len(data) <= limit {
		return data
	}
	if limit < 2 {
		return nil
	}
	var result map[string]json.RawMessage
	if json.Unmarshal(data, &result) == nil {
		var output string
		if json.Unmarshal(result["output"], &output) == nil && output != "" {
			const marker = "\n... [output truncated] ...\n"
			keep := max(400, len(output)-(len(data)-limit)-100)
			if keep < len(output) {
				result["output"], _ = json.Marshal(utf8Prefix(output, keep*3/5) + marker + utf8Suffix(output, keep*2/5))
				result["truncated"] = json.RawMessage("true")
				shaped, _ := json.Marshal(result)
				if len(shaped) <= limit {
					return shaped
				}
			}
		}
	}
	partial := fields{"truncated": true}
	if ok := result["ok"]; ok != nil {
		partial["ok"] = ok
	}
	original := string(data)
	for keep := limit; keep > 0; keep = keep * 4 / 5 {
		partial["partial_json"] = utf8Prefix(original, keep)
		shaped, _ := json.Marshal(partial)
		if len(shaped) <= limit {
			return shaped
		}
	}
	if marker := []byte(`{"truncated":true}`); len(marker) <= limit {
		return marker
	}
	return []byte("{}")
}

func utf8Prefix(text string, end int) string {
	end = max(0, min(end, len(text)))
	for end > 0 && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

func utf8Suffix(text string, length int) string {
	start := len(text) - max(0, min(length, len(text)))
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}
