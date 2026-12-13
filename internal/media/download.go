package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type DownloadOptions struct {
	URL        string `json:"url"`
	Format     string `json:"format"`
	Container  string `json:"container"`
	Height     int    `json:"height"`
	MaxHeight  int    `json:"max_height"`
	FormatCode string `json:"format_code"`
	Compatible bool   `json:"compatible"`
	Playlist   bool   `json:"playlist"`
	Lang       string `json:"lang"`
	Start      string `json:"start_time"`
	End        string `json:"end_time"`
	MediaType  string `json:"media_type"`
}

var formatCode = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9+_./-]{0,59}$")
var language = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,19}$")
var timestamp = regexp.MustCompile(`^([0-9]+:){0,2}[0-9]+(\.[0-9]{1,3})?$`)

func seconds(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if len(s) > 20 || !timestamp.MatchString(s) {
		return 0, errors.New("invalid timestamp")
	}
	var total float64
	for i, p := range strings.Split(s, ":") {
		v, e := strconv.ParseFloat(p, 64)
		if e != nil || i > 0 && v >= 60 {
			return 0, errors.New("invalid timestamp")
		}
		total = total*60 + v
	}
	if total > 9007199254.740 {
		return 0, errors.New("timestamp too large")
	}
	return total, nil
}
func (o DownloadOptions) flags(kind string, c Context) ([]string, error) {
	if !validURL(o.URL) {
		return nil, ValidateURL(o.URL)
	}
	a, e := c.options()
	if e != nil {
		return nil, e
	}
	if o.Playlist {
		a = append(a, "--yes-playlist")
	} else {
		a = append(a, "--playlist-items", "1")
	}
	const titleTemplate = "%(title).140B [%(id).40B]"
	clip := kind == "download_section"
	var template, span, variant string
	if clip {
		if o.Playlist {
			return nil, ValidationError("Clipping is only available for a single video or audio source.")
		}
		if strings.HasPrefix(c.Proxy, "socks") {
			return nil, ValidationError("Clipping is unavailable with a SOCKS proxy. Disable the proxy or use an HTTP proxy.")
		}
		start, e := seconds(o.Start)
		if e != nil {
			return nil, ValidateTimestamp(o.Start, "start_time")
		}
		end, e := seconds(o.End)
		if e != nil {
			return nil, ValidateTimestamp(o.End, "end_time")
		}
		if end <= start {
			return nil, ValidationError("End time must be later than start time.")
		}
		endTime := strconv.FormatFloat(end, 'f', -1, 64)
		span = strconv.FormatFloat(start, 'f', -1, 64) + "-" + endTime
		a = append(a, "--no-overwrites", "--download-sections", "*"+span, "--force-keyframes-at-cuts", "--match-filters", "duration>=?"+endTime+"s")
		if o.MediaType != "audio" && o.MediaType != "video" {
			return nil, errors.New("invalid media type")
		}
		kind = "download_" + o.MediaType
	}
	switch kind {
	case "download_audio":
		format := o.Format
		if format == "" {
			format = "best"
		}
		if !slices.Contains([]string{"best", "mp3", "m4a", "opus", "flac", "wav"}, format) {
			return nil, errors.New("invalid audio format")
		}
		a = append(a, "-f", "bestaudio/best", "-x", "--audio-format", format)
		variant = "audio " + format
		if !clip && (format == "mp3" || format == "m4a") {
			a = append(a, "--convert-thumbnails", "jpg", "--embed-thumbnail")
		}
	case "download_video":
		container := o.Container
		if container == "" {
			container = "mp4"
		}
		if !slices.Contains([]string{"mp4", "mkv", "webm"}, container) {
			return nil, errors.New("invalid container")
		}
		filter := ""
		variant = "video " + container
		for _, height := range []int{o.Height, o.MaxHeight} {
			if height != 0 && (height < 144 || height > 4320) {
				return nil, errors.New("invalid resolution")
			}
		}
		if o.Height > 0 {
			filter = fmt.Sprintf("[height=%d]", o.Height)
			variant += fmt.Sprintf(" %dp", o.Height)
			template = titleTemplate + fmt.Sprintf(" [%dp]", o.Height)
		} else if o.MaxHeight > 0 {
			filter = fmt.Sprintf("[height<=%d]", o.MaxHeight)
			variant += fmt.Sprintf(" %dp-max", o.MaxHeight)
		}
		var selector string
		if filter != "" {
			selector = "bv*" + filter + "+ba/b" + filter
		} else if container == "mp4" {
			selector = "bv*[vcodec^=avc]+ba[acodec^=mp4a]/bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/bv*+ba/b"
		}
		if o.FormatCode != "" {
			if err := ValidateFormatCode(o.FormatCode); err != nil {
				return nil, err
			}
			if filter != "" {
				return nil, ErrFormatResolutionConflict
			}
			selector = o.FormatCode
		}
		if o.Compatible {
			if container != "mp4" || o.FormatCode != "" {
				return nil, ValidationError("compatible requires MP4 and cannot be combined with format_code")
			}
			selector = "bv*[vcodec^=avc]" + filter + "+ba[acodec^=mp4a]/b[vcodec^=avc][acodec^=mp4a]" + filter
		}
		if selector != "" {
			a = append(a, "-f", selector)
		}
		if container == "mp4" && filter != "" && !o.Compatible && o.FormatCode == "" {
			a = append(a, "--merge-output-format", "mp4/mkv")
		} else {
			postprocess := "--remux-video"
			if clip && container == "webm" {
				postprocess = "--recode-video"
			}
			a = append(a, "--merge-output-format", container, postprocess, container)
		}
		if container == "mp4" {
			a = append(a, "--format-sort", "res,vcodec:h264,ext:mp4:m4a")
		}
		if !clip && container != "webm" {
			a = append(a, "--convert-thumbnails", "jpg", "--embed-thumbnail")
		}
	case "download_thumbnail":
		a = append(a, "--write-thumbnail", "--skip-download")
	case "download_subtitles":
		if err := ValidateLang(o.Lang); err != nil {
			return nil, err
		}
		a = append(a, youtubeSubtitleArgs(o.URL)...)
		a = append(a, "--write-subs", "--write-auto-subs", "--sub-langs", "^"+o.Lang+"$", "--skip-download", "--convert-subs", "vtt")
	default:
		return nil, errors.New("unknown media operation")
	}
	if clip {
		template = titleTemplate + " [clip " + span + " " + variant + "]"
	}
	if template != "" {
		a = append(a, "-o", template+".%(ext)s")
	}
	return append(a, "--", o.URL), nil
}

var ErrFormatResolutionConflict = errors.New("choose either a resolution or an exact format code before downloading")

type DownloadResult struct {
	Files    []string `json:"files"`
	Existing []string `json:"existing_files,omitempty"`
}

func (r *Runner) Fetch(ctx context.Context, c Context, kind string, o DownloadOptions) ([]string, error) {
	return r.fetch(ctx, c, kind, o, nil)
}

func (r *Runner) Download(ctx context.Context, c Context, kind string, o DownloadOptions) (DownloadResult, error) {
	return r.DownloadConfirm(ctx, c, kind, o, nil)
}

func (r *Runner) DownloadConfirm(ctx context.Context, c Context, kind string, o DownloadOptions, confirm PlaylistConfirmFunc) (DownloadResult, error) {
	var result DownloadResult
	if confirm != nil && (kind == "download_video" || kind == "download_audio") {
		prompt, err := r.PlaylistInfo(ctx, c, o.URL, "download")
		if err != nil {
			return result, err
		}
		if prompt != nil && prompt.Count > 1 {
			first, _, err := confirmPlaylistAction(confirm, *prompt)
			if err != nil {
				return result, err
			}
			o.Playlist = !first
		}
	}
	files, err := r.fetch(ctx, c, kind, o, &result.Existing)
	result.Files = files
	if o.Height > 0 && Diagnostic(err) == "requested format is not available" {
		err = &diagnosticError{tool: "yt-dlp", detail: fmt.Sprintf("Exact resolution %dp is unavailable. Check available formats before choosing another resolution.", o.Height), cause: err}
	}
	return result, err
}

func (r *Runner) fetch(ctx context.Context, c Context, kind string, o DownloadOptions, reused *[]string) ([]string, error) {
	o.URL = strings.TrimSpace(o.URL)
	var track Track
	if kind == "download_subtitles" {
		if err := ValidateURL(o.URL); err != nil {
			return nil, err
		}
		var err error
		track, c, err = r.resolveSubtitle(ctx, c, o.URL, o.Lang)
		if err != nil {
			return nil, err
		}
		o.Lang = track.Code
		unusedFlag := "--write-auto-subs"
		if track.Type == "auto-original" {
			unusedFlag = "--write-subs"
		}
		return r.saveSubtitleWithFallback(ctx, c, o.URL, o.Lang, func(ctxOpts Context) ([]string, error) {
			args, err := o.flags(kind, ctxOpts)
			if err != nil {
				return nil, err
			}
			return slices.DeleteFunc(args, func(arg string) bool { return arg == unusedFlag }), nil
		}, false, reused)
	}
	a, e := o.flags(kind, c)
	if e != nil {
		return nil, e
	}
	if kind == "download_section" {
		return r.clip(ctx, c, o, a, reused)
	}
	files, err := r.stageDownload(ctx, c, func(dir string) error { _, e := r.run(ctx, "yt-dlp", dir, a); return e }, nil, nil, reused)
	if kind == "download_thumbnail" && errors.Is(err, errNoOutput) {
		return nil, &diagnosticError{tool: "yt-dlp", detail: "yt-dlp reported no saved thumbnail file.", cause: err}
	}
	return files, err
}

// Stage in the destination filesystem. Link publishes without replacing existing files.
func (r *Runner) stage(ctx context.Context, c Context, work func(string) error) ([]string, error) {
	return r.stageOutputs(ctx, c, work, nil, nil)
}

var errNoOutput = errors.New("no file produced")

// A conversion may replace its pinned MP4. Standalone sidecar actions may refresh their own file types.
func (r *Runner) stageOutputs(ctx context.Context, c Context, work func(string) error, original *os.FileInfo, refresh func(string) bool) ([]string, error) {
	return r.stageDownload(ctx, c, work, original, refresh, nil)
}

func (r *Runner) stageDownload(ctx context.Context, c Context, work func(string) error, original *os.FileInfo, refresh func(string) bool, reused *[]string) ([]string, error) {
	return r.stageFiles(ctx, c, work, func(root *os.Root, dir string, files []os.DirEntry) ([]string, error) {
		return publishBatch(ctx, root, dir, files, original, refresh, reused)
	})
}

func (r *Runner) stageFiles(ctx context.Context, c Context, work func(string) error, publishFiles func(*os.Root, string, []os.DirEntry) ([]string, error)) ([]string, error) {
	if !r.mu.TryLock() {
		return nil, errors.New("a media operation is already running")
	}
	defer r.mu.Unlock()
	root, e := openFolder(c.Folder)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	dir, e := os.MkdirTemp(c.Folder, ".vidbutler-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(dir)
	if e = work(dir); e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	files, e := os.ReadDir(dir)
	if e != nil {
		return nil, e
	}
	if len(files) == 0 {
		return nil, errNoOutput
	}
	return publishFiles(root, dir, files)
}
