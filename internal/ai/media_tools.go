package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

type playlistConfirmKey struct{}

func WithPlaylistConfirm(ctx context.Context, confirm media.PlaylistConfirmFunc) context.Context {
	return context.WithValue(ctx, playlistConfirmKey{}, confirm)
}

type urlInput struct {
	URL string `json:"url"`
}
type fileInput struct {
	File   string `json:"file"`
	Format string `json:"format"`
}

var errDeleteSelection = media.ValidationError("Please specify the exact filenames to delete (for example, from list_downloads).")

func mediaTools(r *media.Runner, c media.Context, writeNote captionNoteWriter, discover func(context.Context) int, transcriptBudget int, request string) []Tool {
	stringProperty := func(description string, allowed ...string) fields {
		property := fields{"type": "string", "description": description}
		if len(allowed) > 0 {
			property["enum"] = allowed
		}
		return property
	}
	integerProperty := func(description string, min, max int64) fields {
		return fields{"type": "integer", "description": description, "minimum": min, "maximum": max}
	}
	schema := fields{
		"source_lang":             stringProperty("Source caption code. Omit for original language."),
		"target_lang":             stringProperty("Target language code such as ja or zh-Hans."),
		"subtitle_format":         stringProperty("Separate subtitle format, default srt.", "srt", "vtt"),
		"keep_subtitles":          fields{"type": "boolean", "description": "Also save translated subtitles separately."},
		"keep_original_subtitles": fields{"type": "boolean", "description": "Also keep the original VTT."},
		"keep_original_video":     fields{"type": "boolean", "description": "Also save the clean video."},
		"url":                     stringProperty("The HTTP(S) URL of the video or page, exactly as given by the user."),
		"file":                    stringProperty("The local filename from list_downloads or a recent download result."),
		"format":                  stringProperty("Audio output format. Best preserves the original audio stream. Use MP3 for legacy playback compatibility.", "best", "m4a", "mp3", "opus", "flac", "wav"),
		"container":               stringProperty("Explicit output container. Omit unless requested: resolution-based video merges prefer MP4 with MKV fallback. Clips default to MP4.", "mp4", "mkv", "webm"),
		"lang":                    stringProperty("Subtitle language code from list_subtitles, such as en or zh-Hans."),
		"codec":                   stringProperty("Video codec for burned-in subtitles. Defaults to H.264.", "h264", "hevc"),
		"position":                stringProperty("Placement of burned-in subtitles. Defaults to bottom.", "bottom", "top"),
		"height":                  integerProperty("Preferred height; fallback is lower only.", 144, 4320),
		"exact_height":            fields{"type": "boolean", "description": "Require the specified video height without fallback."},
		"max_height":              integerProperty("Maximum vertical resolution in pixels. Use only for an explicit cap.", 144, 4320),
		"compatible":              fields{"type": "boolean", "description": "Choose an H.264/AAC MP4 download for playback compatibility."},
		"playlist_items":          fields{"type": "array", "items": integerProperty("One-based video index", 1, media.PlaylistInspectionLimit), "description": "Distinct entry numbers from a playlist preview. Omit playlist when selecting entries."},
		"playlist":                fields{"type": "boolean", "description": "Set true only when the user explicitly requests a whole playlist."},
		"format_code":             stringProperty("Exact yt-dlp stream ID or ID combination from list_formats, such as 137+140-0."),
		"media_type":              stringProperty("Whether the clip should contain video or audio only.", "video", "audio"),
		"start_time":              stringProperty("Clip start in seconds, M:SS or H:MM:SS, optionally with up to three decimals."),
		"end_time":                stringProperty("Clip end in seconds, M:SS or H:MM:SS, optionally with up to three decimals."),
		"mode":                    stringProperty("Summarize the full transcript or read one page. Defaults to summary.", "summary", "page"),
		"page":                    integerProperty("One-based page number. Defaults to 1.", 1, 9007199254740991),
		"files":                   fields{"type": "array", "items": fields{"type": "string"}, "description": "Up to 20 exact file names from list_downloads or another tool result."},
	}
	props := func(names string) fields {
		p := fields{}
		for _, n := range strings.Fields(names) {
			p[n] = schema[n]
		}
		return p
	}
	var tools []Tool
	for _, s := range []struct {
		name, desc string
		run        func(context.Context, media.Context, string) (any, error)
	}{
		{"get_online_video_info", "Read video details or the title, count and first 100 entries of a playlist.", func(ctx context.Context, c media.Context, u string) (any, error) {
			p, video, err := r.InspectSource(ctx, c, u, "info")
			if err != nil {
				return nil, err
			}
			if p != nil {
				playlist := fields{
					"ok": true, "is_playlist": true, "title": p.Title,
					"playlist_count": p.Count, "known_total": p.KnownTotal, "entries": p.Entries,
				}
				return summarizedResult{data: playlist, summary: playlist}, nil
			}
			return video, nil
		}},
		{"list_formats", "List stream IDs for one video. On playlists this checks only the first entry, which may be unavailable.", func(ctx context.Context, c media.Context, u string) (any, error) { return r.ListFormats(ctx, c, u) }},
		{"list_subtitles", "List manual subtitles, or the original-language automatic track if there are no manual subtitles.", func(ctx context.Context, c media.Context, u string) (any, error) {
			tracks, err := r.Tracks(ctx, c, u)
			return media.SubtitleListing{OK: err == nil, Subtitles: tracks, Auto: len(tracks) > 0 && tracks[0].Type == "auto-original"}, err
		}},
	} {
		tools = append(tools, define(s.name, s.desc, props("url"), []string{"url"}, func(v urlInput) (Action, error) {
			return Action{URL: v.URL, Run: func(ctx context.Context) (any, error) { return s.run(ctx, c, v.URL) }}, nil
		}))
	}
	for _, s := range []struct{ name, desc, fields, required string }{
		{"download_video", "Download video. Use height for a preferred resolution with downward fallback and max_height for a ceiling.", "url container height exact_height max_height format_code compatible playlist playlist_items", "url"},
		{"download_audio", "Download audio in best (default), m4a, mp3, opus, flac or wav format.", "url format playlist playlist_items", "url"},
		{"download_section", "Download a time range. Set media_type to video or audio and give start and end timestamps.", "url media_type start_time end_time format height exact_height max_height container", "url media_type start_time end_time"},
		{"download_thumbnail", "Save the thumbnail.", "url", "url"},
		{"download_subtitles", "Save a caption track as WebVTT.", "url lang", "url lang"},
	} {
		tools = append(tools, define(s.name, s.desc, props(s.fields), strings.Fields(s.required), func(v media.DownloadOptions) (Action, error) {
			if s.name == "download_video" && v.FormatCode != "" && (v.Height > 0 || v.MaxHeight > 0) {
				return Action{}, media.ErrFormatResolutionConflict
			}
			action := Action{URL: v.URL, Risky: v.Playlist || v.PlaylistItems != nil, Run: func(ctx context.Context) (any, error) {
				confirm, _ := ctx.Value(playlistConfirmKey{}).(media.PlaylistConfirmFunc)
				return r.DownloadConfirm(ctx, c, s.name, v, confirm)
			}}
			if s.name == "download_video" || s.name == "download_audio" {
				action.download = &v
				action.hasPicker = func(ctx context.Context) (bool, error) {
					confirm, _ := ctx.Value(playlistConfirmKey{}).(media.PlaylistConfirmFunc)
					if confirm == nil {
						return false, nil
					}
					return r.PreviewPlaylist(ctx, c, &v)
				}
			}
			return action, nil
		}))
	}
	for _, s := range []struct {
		name, desc, fields string
		risky              bool
	}{
		{"get_local_media_info", "Inspect a file from list_downloads.", "file", false},
		{"reencode_mp4", "Re-encode to H.264/AAC. An MP4 input is replaced after successful encoding.", "file", true},
		{"extract_audio_from_file", "Extract audio from a local file.", "file format", false},
	} {
		tools = append(tools, define(s.name, s.desc, props(s.fields), []string{"file"}, func(v fileInput) (Action, error) {
			if s.risky {
				if err := media.ValidateFileHint(v.File); err != nil {
					return Action{}, err
				}
			}
			return Action{Risky: s.risky, Run: func(ctx context.Context) (any, error) {
				switch s.name {
				case "get_local_media_info":
					probe, err := r.LocalInfo(ctx, c, v.File)
					if err != nil {
						return nil, err
					}
					return summarizedResult{probe, fields{"message": localMediaSummary(probe)}}, nil
				case "reencode_mp4":
					return r.ReencodeConversion(ctx, c, v.File)
				default:
					file, err := r.Audio(ctx, c, v.File, v.Format)
					return summarizedResult{fields{"ok": err == nil, "file": file, "files": []string{file}, "message": file}, fields{"message": file}}, err
				}
			}}, nil
		}, "file"))
	}
	tools = append(tools, define("download_with_hardsub", "Download fresh video and captions from a URL and burn the subtitles into a finished MP4. Existing files are kept in place.", props("url lang codec position"), []string{"url", "lang"}, func(v struct{ URL, Lang, Codec, Position string }) (Action, error) {
		return Action{URL: v.URL, Risky: true, Run: func(ctx context.Context) (any, error) {
			return r.HardsubConversion(ctx, c, v.URL, v.Lang, v.Codec, v.Position)
		}}, nil
	}),
		define("list_downloads", "List files in the download folder.", fields{}, nil, func(struct{}) (Action, error) {
			return Action{Run: func(context.Context) (any, error) {
				files, count, err := media.ListWithCount(c.Folder)
				return summarizedResult{media.DownloadListing{OK: err == nil, Folder: c.Folder, Total: count, Files: files}, fields{"total_files": count}}, err
			}}, nil
		}),
		define("delete_files", "Delete exact file names in the download folder.", props("files"), []string{"files"}, func(v struct{ Files []json.RawMessage }) (Action, error) {
			if len(v.Files) == 0 {
				if _, count, err := media.ListWithCount(c.Folder); err == nil && count == 0 {
					return Action{Immediate: fields{
						"ok": true, "message": "There are no files in the download folder to delete.",
						"deleted": []string{}, "skipped": []string{},
					}}, nil
				}
				return Action{}, errDeleteSelection
			}
			names := make([]string, len(v.Files))
			for i, entry := range v.Files {
				var name *string
				if err := json.Unmarshal(entry, &name); err != nil || name == nil {
					return Action{}, media.ValidationError(`"files[]" must be a string.`)
				}
				names[i] = *name
			}
			return Action{Risky: true, Run: func(ctx context.Context) (any, error) {
				return media.DeleteFiles(ctx, c.Folder, names)
			}}, nil
		}, "files"))
	cache := struct {
		url, lang  string
		pages      []media.CaptionPage
		pagesRead  int
		pageLimit  int
		transcript media.CaptionTranscript
		summaries  map[int]fields
	}{}
	tools = append(tools, define("get_video_transcript", "Read timestamped caption text or notes. Set mode to summary or page.", props("url lang mode page"), []string{"url"}, func(v struct {
		URL, Lang, Mode string
		Page            int
	}) (Action, error) {
		return Action{URL: v.URL, Run: func(ctx context.Context) (any, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if v.Mode == "page" && cache.pagesRead >= 6 {
				return nil, media.ValidationError("The transcript page read limit was reached. Use summary mode to cover the full transcript.")
			}
			if discover != nil {
				transcriptBudget = discover(ctx)
				discover = nil
			}
			if cache.pages == nil || v.URL != cache.url || (v.Lang != cache.lang && v.Lang != cache.transcript.Track.Code) {
				transcript, e := r.TimedTranscript(ctx, c, v.URL, v.Lang)
				if e != nil {
					return nil, e
				}
				cache.pageLimit = min(10000, transcriptBudget)
				cache.url, cache.lang, cache.pages = v.URL, v.Lang, transcript.Pages(cache.pageLimit)
				cache.transcript = transcript
				cache.summaries = make(map[int]fields)
			}
			page := max(1, v.Page)
			if page > len(cache.pages) {
				return nil, media.ValidationError(fmt.Sprintf("Transcript page is unavailable. The transcript has %d pages.", len(cache.pages)))
			}
			selected := cache.pages[page-1]
			data := fields{"ok": true, "page": page, "total_pages": len(cache.pages),
				"language": cache.transcript.Track.Code, "is_auto_generated": cache.transcript.Track.Type == "auto-original",
				"from": selected.From, "next_page": nil}
			if v.Mode == "page" {
				cache.pagesRead++
				data["transcript"], data["last_page"], data["through"] = selected.Text, page, selected.Through
				if page < len(cache.pages) {
					data["next_page"] = page + 1
				}
				return summarizedResult{data, fields{"from": selected.From, "through": selected.Through}}, nil
			}
			through := selected.Through
			for _, next := range cache.pages[page:] {
				through = media.LaterCaptionTime(through, next.Through)
			}
			summaryRange := fields{"from": selected.From, "through": through}
			data["last_page"], data["through"] = len(cache.pages), through
			if notes, ok := cache.summaries[page]; ok {
				maps.Copy(data, notes)
				return summarizedResult{data, summaryRange}, nil
			}
			for {
				pages := cache.pages[page-1:]
				// Keep page numbers stable when only the summary batches need to shrink.
				if transcriptBudget < cache.pageLimit {
					pages = cache.transcript.PagesFrom(selected, transcriptBudget)
				}
				notes, err := transcriptNotes(ctx, writeNote, pages, transcriptBudget, request)
				if err == nil {
					cache.summaries[page] = notes
					maps.Copy(data, notes)
					return summarizedResult{data, summaryRange}, nil
				}
				if !isContextLimit(err) || transcriptBudget <= settings.MinTranscriptInputChars || ctx.Err() != nil {
					return nil, err
				}
				transcriptBudget = max(settings.MinTranscriptInputChars, transcriptBudget/2)
				event(ctx, fields{"type": "progress", "text": "Retrying with smaller caption batches…"})
			}
		}}, nil
	}))
	for _, spec := range []struct {
		name, desc, extra string
		burn              bool
	}{
		{"translate_subtitles", "Translate captions with AI for a full video or time range and save a separate subtitle file.", "", false},
		{"download_with_translated_hardsub", "Translate captions with AI and burn them into a full MP4 or a clip. For clips pass start_time and end_time.", " position codec keep_subtitles keep_original_video", true},
	} {
		tools = append(tools, define(spec.name, spec.desc, props("url source_lang target_lang subtitle_format keep_original_subtitles start_time end_time"+spec.extra), []string{"url", "target_lang"}, func(o media.TranslationOptions) (Action, error) {
			if err := media.ValidateLang(o.Target); err != nil {
				return Action{}, err
			}
			if o.Source != "" {
				if err := media.ValidateLang(o.Source); err != nil {
					return Action{}, err
				}
			}
			if o.End != "" && o.Start == "" {
				o.Start = "0"
			}
			var source media.TranslationSource
			return Action{URL: o.URL, translationPreview: func(ctx context.Context) (fields, error) {
				event(ctx, fields{"type": "progress", "text": "Reading subtitles…"})
				var err error
				source, err = r.TranslationSource(ctx, c, o, spec.burn)
				if err != nil {
					return nil, err
				}
				return fields{
					"url": o.URL, "source_lang": source.Track.Code, "target_lang": o.Target,
					"duration": source.Duration, "cue_count": len(source.Lines),
					"start_time": o.Start, "end_time": o.End,
					"position": o.Position, "codec": o.Codec, "subtitle_format": o.Format,
					"keep_subtitles": o.KeepSubtitles, "keep_original_video": o.KeepVideo,
					"keep_original_subtitles": o.KeepOriginal,
				}, nil
			}, Run: func(ctx context.Context) (any, error) {
				if discover != nil {
					transcriptBudget = discover(ctx)
					discover = nil
				}
				lines, err := translateLines(ctx, writeNote, source.Lines, source.Track.Code, o.Target, transcriptBudget)
				if err != nil {
					return nil, err
				}
				if spec.burn {
					event(ctx, fields{"type": "progress", "text": "Downloading video…"})
				}
				return r.SaveTranslation(ctx, c, o, source, lines, spec.burn)
			}}, nil
		}))
	}
	return tools
}

// TurnTools returns a fresh per-turn transcript cache sized for the configured provider.
func (c *Client) TurnTools(r *media.Runner, ctx media.Context, request string, override int) []Tool {
	var discover func(context.Context) int
	if override == 0 {
		discover = func(ctx context.Context) int { return c.transcriptBudget(ctx, request) }
	}
	return mediaTools(r, ctx, c.writeCaptionNote, discover, override, request)
}
