package ai

import (
	"context"
	"errors"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

type urlInput struct {
	URL string `json:"url"`
}
type fileInput struct {
	File   string `json:"file"`
	Format string `json:"format"`
}

var errDeleteSelection = errors.New("Please specify the exact filenames to delete (for example, from list_downloads).")

func MediaTools(r *media.Runner, c media.Context) []Tool {
	return mediaTools(r, c, nil, nil, 60000, "")
}
func mediaTools(r *media.Runner, c media.Context, writeNote captionNoteWriter, discover func(context.Context) int, transcriptBudget int, request string) []Tool {
	str := fields{"type": "string"}
	num := fields{"type": "integer"}
	flag := fields{"type": "boolean"}
	schema := fields{"url": str, "file": str, "format": str, "container": str, "lang": str, "codec": str, "position": str, "height": num, "max_height": num, "compatible": flag, "playlist": flag, "format_code": str, "media_type": str, "start_time": str, "end_time": str, "mode": str, "page": num}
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
		{"get_online_video_info", "Read the title, duration, uploader and live status.", func(ctx context.Context, c media.Context, u string) (any, error) { return r.Info(ctx, c, u) }},
		{"list_formats", "List available audio and video formats and their exact stream IDs.", func(ctx context.Context, c media.Context, u string) (any, error) { return r.ListFormats(ctx, c, u) }},
		{"list_subtitles", "List manual and original-language automatic subtitle tracks.", func(ctx context.Context, c media.Context, u string) (any, error) { return r.Tracks(ctx, c, u) }},
	} {
		tools = append(tools, define(s.name, s.desc, props("url"), []string{"url"}, func(v urlInput) (Action, error) {
			return Action{URL: v.URL, Run: func(ctx context.Context) (any, error) { return s.run(ctx, c, v.URL) }}, nil
		}))
	}
	for _, s := range []struct{ name, desc, fields, required string }{
		{"download_video", "Download video. Use height for exact resolution and max_height for a ceiling.", "url container height max_height format_code compatible playlist", "url"},
		{"download_audio", "Download audio in best (default), m4a, mp3, opus, flac or wav format.", "url format playlist", "url"},
		{"download_section", "Download a time range. Set media_type to video or audio and give start and end timestamps.", "url media_type start_time end_time format height max_height container", "url media_type start_time end_time"},
		{"download_thumbnail", "Save the thumbnail.", "url", "url"},
		{"download_subtitles", "Save a caption track as WebVTT.", "url lang", "url lang"},
	} {
		tools = append(tools, define(s.name, s.desc, props(s.fields), strings.Fields(s.required), func(v media.DownloadOptions) (Action, error) {
			if s.name == "download_video" && v.FormatCode != "" && (v.Height > 0 || v.MaxHeight > 0) {
				return Action{}, media.ErrFormatResolutionConflict
			}
			return Action{URL: v.URL, Risky: v.Playlist, Run: func(ctx context.Context) (any, error) { return r.Download(ctx, c, s.name, v) }}, nil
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
			return Action{Risky: s.risky, Run: func(ctx context.Context) (any, error) {
				switch s.name {
				case "get_local_media_info":
					probe, err := r.Probe(ctx, c, v.File)
					if err != nil {
						return nil, err
					}
					return summarizedResult{probe, fields{"message": localMediaSummary(v.File, probe)}}, nil
				case "reencode_mp4":
					return r.ReencodeConversion(ctx, c, v.File)
				default:
					return r.Audio(ctx, c, v.File, v.Format)
				}
			}}, nil
		}))
	}
	tools = append(tools, define("download_with_hardsub", "Download fresh video and captions from a URL and burn the subtitles into a finished MP4. Existing files are kept in place.", props("url lang codec position"), []string{"url", "lang"}, func(v struct{ URL, Lang, Codec, Position string }) (Action, error) {
		return Action{URL: v.URL, Risky: true, Run: func(ctx context.Context) (any, error) {
			return r.HardsubConversion(ctx, c, v.URL, v.Lang, v.Codec, v.Position)
		}}, nil
	}),
		define("list_downloads", "List files in the download folder.", fields{}, nil, func(struct{}) (Action, error) {
			return Action{Run: func(context.Context) (any, error) {
				files, count, err := media.ListWithCount(c.Folder)
				return summarizedResult{files, fields{"total_files": count}}, err
			}}, nil
		}),
		define("delete_files", "Delete exact file names in the download folder.", fields{"files": fields{"type": "array", "items": str}}, []string{"files"}, func(v struct{ Files []string }) (Action, error) {
			if len(v.Files) == 0 {
				return Action{}, errDeleteSelection
			}
			return Action{Risky: true, Run: func(ctx context.Context) (any, error) {
				return media.DeleteFiles(ctx, c.Folder, v.Files)
			}}, nil
		}))
	cache := struct {
		url, lang  string
		pages      []media.CaptionPage
		pagesRead  int
		pageLimit  int
		transcript media.CaptionTranscript
		summaries  map[int]string
	}{}
	tools = append(tools, define("get_video_transcript", "Read timestamped caption text or notes. Set mode to summary or page.", props("url lang mode page"), []string{"url"}, func(v struct {
		URL, Lang, Mode string
		Page            int
	}) (Action, error) {
		if (v.Mode != "" && v.Mode != "page" && v.Mode != "summary") || v.Page < 0 {
			return Action{}, errors.New("invalid transcript request")
		}
		return Action{URL: v.URL, Run: func(ctx context.Context) (any, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if discover != nil {
				transcriptBudget = discover(ctx)
				discover = nil
			}
			if cache.pages == nil || v.URL != cache.url || v.Lang != cache.lang {
				transcript, e := r.TimedTranscript(ctx, c, v.URL, v.Lang)
				if e != nil {
					return nil, e
				}
				cache.pageLimit = min(10000, transcriptBudget)
				cache.url, cache.lang, cache.pages = v.URL, v.Lang, transcript.Pages(cache.pageLimit)
				cache.transcript = transcript
				cache.summaries = make(map[int]string)
			}
			page := max(1, v.Page)
			if page > len(cache.pages) {
				return nil, errors.New("page unavailable")
			}
			selected := cache.pages[page-1]
			if v.Mode == "page" {
				if cache.pagesRead >= 6 {
					return nil, errors.New("page limit reached")
				}
				cache.pagesRead++
				data := fields{"page": page, "pages": len(cache.pages), "content": selected.Text}
				return summarizedResult{data, fields{"from": selected.From, "through": selected.Through}}, nil
			}
			summaryRange := fields{"from": selected.From, "through": cache.pages[len(cache.pages)-1].Through}
			if notes, ok := cache.summaries[page]; ok {
				return summarizedResult{notes, summaryRange}, nil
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
					return summarizedResult{notes, summaryRange}, nil
				}
				if !isContextLimit(err) || transcriptBudget <= settings.MinTranscriptInputChars || ctx.Err() != nil {
					return nil, err
				}
				transcriptBudget = max(settings.MinTranscriptInputChars, transcriptBudget/2)
				event(ctx, fields{"type": "progress", "text": "Retrying with smaller caption batches…"})
			}
		}}, nil
	}))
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
