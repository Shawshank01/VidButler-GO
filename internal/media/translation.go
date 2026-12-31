package media

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

type TranslationOptions struct {
	Start         string `json:"start_time,omitempty"`
	End           string `json:"end_time,omitempty"`
	URL           string `json:"url"`
	Source        string `json:"source_lang,omitempty"`
	Target        string `json:"target_lang"`
	Format        string `json:"subtitle_format,omitempty"`
	KeepOriginal  bool   `json:"keep_original_subtitles,omitempty"`
	KeepVideo     bool   `json:"keep_original_video,omitempty"`
	KeepSubtitles bool   `json:"keep_subtitles,omitempty"`
	Position      string `json:"position,omitempty"`
	Codec         string `json:"codec,omitempty"`
}

type TranslationSource struct {
	Track    Track
	Duration string
	Lines    []string
	cues     []captionCue
	original []byte
	stem     string
	clip     *DownloadOptions
}

// A missing end is only valid for a full-length translation.
func (o TranslationOptions) clipOptions() (*DownloadOptions, error) {
	if o.Start == "" && o.End == "" {
		return nil, nil
	}
	if o.Start == "" {
		o.Start = "0"
	}
	start, err := seconds(o.Start)
	if err != nil {
		return nil, ValidateTimestamp(o.Start, "start_time")
	}
	end, err := seconds(o.End)
	if err != nil {
		return nil, ValidateTimestamp(o.End, "end_time")
	}
	if end <= start {
		return nil, ValidationError("End time must be later than start time.")
	}
	return &DownloadOptions{URL: o.URL, MediaType: "video", Start: strconv.FormatFloat(start, 'f', -1, 64), End: strconv.FormatFloat(end, 'f', -1, 64)}, nil
}

func cueTime(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// Intersect cues with [start,end) in integer milliseconds before sending any text to AI.
func (s *TranslationSource) trimToClip(clip *DownloadOptions) error {
	ms := func(t string) int64 { return int64(math.Round(captionSeconds(t) * 1000)) }
	start, end := ms(clip.Start), ms(clip.End)
	var selected []captionCue
	for _, cue := range s.cues {
		from, through := max(start, ms(cue.start)), min(end, ms(cue.through))
		if from >= through {
			continue
		}
		selected = append(selected, captionCue{text: cue.text, start: cueTime(from - start), through: cueTime(through - start), endSeconds: float64(through-start) / 1000})
	}
	if len(selected) == 0 {
		return ValidationError("No subtitles overlap the requested time range.")
	}
	s.clip = clip
	s.cues = selected
	s.Duration = cueTime(end - start)
	s.stem += " [clip " + clip.Start + "-" + clip.End + "]"
	return nil
}

func (r *Runner) TranslationSource(ctx context.Context, c Context, o TranslationOptions, burn bool) (TranslationSource, error) {
	var source TranslationSource
	clip, err := o.clipOptions()
	if err != nil {
		return source, err
	}
	if burn {
		if clip != nil {
			if _, err := clip.flags("download_section", c); err != nil {
				return source, err
			}
		}
		ok, err := r.FFmpegSupportsSubtitles(ctx)
		if err != nil {
			return source, err
		}
		if !ok {
			return source, errMissingSubtitlesFilter
		}
	}
	m, sc, err := r.subtitleMetadata(ctx, c, o.URL)
	if err != nil {
		return source, err
	}
	if clip != nil && m.DurationSeconds != nil && *m.DurationSeconds > 0 && captionSeconds(clip.End) > *m.DurationSeconds {
		return source, ValidationError("The clip ends after the video. Choose an earlier end time.")
	}
	dir, err := os.MkdirTemp("", "vidbutler-translation-")
	if err != nil {
		return source, err
	}
	defer os.RemoveAll(dir)
	track, err := r.fetchCaption(ctx, sc, o.URL, o.Source, dir, m, true)
	if err != nil {
		return source, err
	}
	transcript, raw, err := readCaptions(dir, track)
	if err != nil {
		return source, err
	}
	stem := strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) || strings.ContainsRune(`/\:*?"<>|`, ch) {
			return '_'
		}
		return ch
	}, m.Title)
	stem = strings.Trim(stem, " .")
	// Leave room for language tags and suffixes within the filename byte limit.
	for i := range stem {
		if i >= 165 {
			stem = stem[:i]
			break
		}
	}
	if stem == "" || !validName(stem) {
		stem = "Video"
	}
	source = TranslationSource{Track: track, Duration: m.videoInfo().Duration, original: raw, cues: transcript.cues, stem: stem}
	if clip != nil {
		if err := source.trimToClip(clip); err != nil {
			return source, err
		}
	}
	for _, cue := range source.cues {
		source.Lines = append(source.Lines, cue.text)
	}
	if clip != nil && o.KeepOriginal {
		source.original, err = source.render(source.Lines, "vtt")
	}
	return source, err
}

func subtitleTime(t, format string) string {
	if strings.Count(t, ":") == 1 {
		t = "00:" + t
	}
	if format == "srt" {
		return strings.Replace(t, ".", ",", 1)
	}
	return t
}

func (s TranslationSource) render(lines []string, format string) ([]byte, error) {
	if len(lines) == 0 || len(lines) != len(s.cues) {
		return nil, ValidationError("Incomplete subtitle translation.")
	}
	var out strings.Builder
	if format == "vtt" {
		out.WriteString("WEBVTT\n\n")
	}
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	for i, cue := range s.cues {
		line := strings.Join(strings.Fields(lines[i]), " ")
		if line == "" || strings.IndexFunc(line, unicode.IsControl) >= 0 {
			return nil, ValidationError("Invalid translated subtitle.")
		}
		fmt.Fprintf(&out, "%d\n%s --> %s\n%s\n\n", i+1, subtitleTime(cue.start, format), subtitleTime(cue.through, format), escape.Replace(line))
	}
	return []byte(out.String()), nil
}

func (r *Runner) SaveTranslation(ctx context.Context, c Context, o TranslationOptions, s TranslationSource, lines []string, burn bool) ([]string, error) {
	if err := ValidateLang(o.Target); err != nil {
		return nil, err
	}
	if err := ValidateLang(s.Track.Code); err != nil {
		return nil, err
	}
	if o.Format == "" {
		o.Format = "srt"
	}
	if o.Format != "srt" && o.Format != "vtt" {
		return nil, ValidationError("Invalid subtitle format.")
	}
	if o.Codec == "" {
		o.Codec = "h264"
	}
	if o.Codec != "h264" && o.Codec != "hevc" {
		return nil, ValidationError("Invalid video codec.")
	}
	if o.Position != "" && o.Position != "top" && o.Position != "bottom" {
		return nil, ValidationError("Invalid subtitle position.")
	}
	// The clip downloader stages its own files under the runner lock. Finish
	// that step in a private folder before staging the final outputs together.
	var clipPath string
	if burn && s.clip != nil {
		if !filepath.IsAbs(c.Folder) {
			return nil, ValidationError("Select a download folder in the app first.")
		}
		tmp, err := os.MkdirTemp(c.Folder, ".vidbutler-clip-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		private := c
		private.Folder = tmp
		files, err := r.fetch(ctx, private, "download_section", *s.clip, nil)
		if err != nil {
			return nil, err
		}
		if len(files) != 1 {
			return nil, ValidationError("Expected a single video clip.")
		}
		clipPath = filepath.Join(tmp, files[0])
	}
	base := s.stem + "." + o.Target
	return r.stageDownload(ctx, c, func(dir string) error {
		if o.KeepOriginal {
			name := s.stem + "." + s.Track.Code + ".vtt"
			if strings.EqualFold(name, base+".vtt") {
				name = s.stem + ".original." + s.Track.Code + ".vtt"
			}
			if err := os.WriteFile(filepath.Join(dir, name), s.original, 0600); err != nil {
				return err
			}
		}
		if !burn || o.KeepSubtitles {
			data, err := s.render(lines, o.Format)
			if err != nil {
				return err
			}
			if err = os.WriteFile(filepath.Join(dir, base+"."+o.Format), data, 0600); err != nil {
				return err
			}
		}
		if !burn {
			return nil
		}
		data, err := s.render(lines, "vtt")
		if err != nil {
			return err
		}
		scratch, err := os.MkdirTemp(dir, ".render-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(scratch)
		if clipPath != "" {
			if err := os.Rename(clipPath, filepath.Join(scratch, "video.mp4")); err != nil {
				return err
			}
		} else {
			args, err := (DownloadOptions{URL: o.URL}).sourceArgs(c)
			if err != nil {
				return err
			}
			_, err = r.run(ctx, "yt-dlp", scratch, append(args, "-f", "bestvideo+bestaudio/best", "-o", "video.%(ext)s", "--", o.URL))
			if err != nil {
				return err
			}
		}
		video, _, _, err := scanHardsubDir(scratch, false, "")
		if err != nil {
			return err
		}
		if video == "" {
			return errNoOutput
		}
		if err = os.WriteFile(filepath.Join(scratch, "caption.vtt"), data, 0600); err != nil {
			return err
		}
		input, err := openInput(scratch, video)
		if err != nil {
			return err
		}
		if r.OnProgress != nil {
			r.OnProgress("Rendering translated subtitles…")
		}
		err = r.encodeClassic(ctx, scratch, input, filepath.Join(dir, base+".hardsub.mp4"), "", "caption.vtt", o.Codec, o.Position)
		input.Close()
		if err != nil {
			return err
		}
		if o.KeepVideo {
			return os.Rename(filepath.Join(scratch, video), filepath.Join(dir, s.stem+filepath.Ext(video)))
		}
		return nil
	}, nil, nil, nil)
}
