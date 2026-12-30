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
	preview       *PlaylistPrompt
	previewed     bool
	URL           string `json:"url"`
	Format        string `json:"format"`
	Container     string `json:"container"`
	Height        int    `json:"height"`
	ExactHeight   bool   `json:"exact_height"`
	MaxHeight     int    `json:"max_height"`
	FormatCode    string `json:"format_code"`
	Compatible    bool   `json:"compatible"`
	Playlist      bool   `json:"playlist"`
	PlaylistItems []int  `json:"playlist_items"`
	Lang          string `json:"lang"`
	Start         string `json:"start_time"`
	End           string `json:"end_time"`
	MediaType     string `json:"media_type"`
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
func (o DownloadOptions) sourceArgs(c Context) ([]string, error) {
	if err := ValidateURL(o.URL); err != nil {
		return nil, err
	}
	a, err := c.options()
	if err != nil {
		return nil, err
	}
	if o.PlaylistItems != nil {
		if o.Playlist || len(o.PlaylistItems) == 0 {
			return nil, ValidationError("Choose either specific videos or the entire playlist.")
		}
		return playlistArgs(a, o.PlaylistItems), nil
	}
	if o.Playlist {
		return append(a, "--yes-playlist"), nil
	}
	return append(a, "--playlist-items", "1"), nil
}

func (o DownloadOptions) heightLimit() int {
	if o.Height > 0 && (o.MaxHeight == 0 || o.Height < o.MaxHeight) {
		return o.Height
	}
	return o.MaxHeight
}

// AllowMKVFallback applies to resolution-based full video merges without a required container.
func (o DownloadOptions) AllowMKVFallback() bool {
	return o.Container == "" && !o.Compatible && (o.Height > 0 || o.MaxHeight > 0)
}

func (o DownloadOptions) flags(kind string, c Context) ([]string, error) {
	a, err := o.sourceArgs(c)
	if err != nil {
		return nil, err
	}
	const titleTemplate = "%(title).140B [%(id).40B]"
	clip := kind == "download_section"
	if o.ExactHeight && (o.Height == 0 || o.MaxHeight > 0 && o.MaxHeight < o.Height || kind == "download_audio" || clip && o.MediaType != "video") {
		return nil, ValidationError("Exact resolution requires a video height within the maximum.")
	}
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
		variant = "video " + container
		for _, height := range []int{o.Height, o.MaxHeight} {
			if height != 0 && (height < 144 || height > 4320) {
				return nil, errors.New("invalid resolution")
			}
		}
		if o.Compatible && (container != "mp4" || o.FormatCode != "") {
			return nil, ValidationError("compatible requires MP4 and cannot be combined with format_code")
		}
		selector := o.FormatCode
		if selector != "" {
			if err := ValidateFormatCode(selector); err != nil {
				return nil, err
			}
			if o.Height > 0 || o.MaxHeight > 0 {
				return nil, ErrFormatResolutionConflict
			}
		} else if o.Height > 0 || o.MaxHeight > 0 || container == "mp4" {
			selectVideo := func(filter string) string {
				if o.Compatible {
					return "bv[vcodec^=avc]" + filter + "+ba[acodec^=mp4a]/b[vcodec^=avc][acodec^=mp4a]" + filter
				}
				return "bv*" + filter + "+ba/b" + filter
			}
			limit := o.heightLimit()
			if o.MaxHeight > 0 {
				variant += fmt.Sprintf(" %dp-max", o.MaxHeight)
			}
			filter := ""
			if limit > 0 {
				filter = fmt.Sprintf("[height<=%d]", limit)
			}
			selector = selectVideo(filter)
			if o.Height > 0 && o.Height == limit {
				exact := selectVideo(fmt.Sprintf("[height=%d]", o.Height))
				if o.ExactHeight {
					selector = exact
				} else {
					selector = exact + "/" + selector
				}
			}
			if limit > 0 {
				variant += " %(height)sp"
				template = titleTemplate + " [%(height)sp]"
			}
		}
		if selector != "" {
			a = append(a, "-f", selector)
		}
		postprocess := "--remux-video"
		if clip && container == "webm" {
			postprocess = "--recode-video"
		}
		if !clip && o.AllowMKVFallback() {
			a = append(a, "--merge-output-format", "mp4/mkv")
		} else {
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
	default:
		return nil, errors.New("unknown media operation")
	}
	if clip {
		template = titleTemplate + " [clip " + span + " " + variant + "]"
	} else if o.Playlist || o.PlaylistItems != nil {
		// Distinguish requested variants even when yt-dlp picks the same fallback height.
		if o.Height > 0 {
			variant += fmt.Sprintf(" target-%dp", o.Height)
		}
		if o.Compatible {
			variant += " compatible"
		}
		if o.FormatCode != "" {
			variant += " " + strings.ReplaceAll(o.FormatCode, "/", "~")
		}
		template = "%(title).110B [%(id).40B] [" + variant + "]"
	}
	if template != "" {
		a = append(a, "-o", template+".%(ext)s")
	}
	return append(a, "--", o.URL), nil
}

var ErrFormatResolutionConflict = errors.New("choose either a resolution or an exact format code before downloading")

type DownloadResult struct {
	ConfirmedPlaylist *ConfirmedPlaylist `json:"confirmed_playlist,omitempty"`
	Files             []string           `json:"files"`
	Existing          []string           `json:"existing_files,omitempty"`
}

// PreviewPlaylist retains the exact playlist used to decide whether the picker
// will handle approval. Reuse it for this download only.
func (r *Runner) PreviewPlaylist(ctx context.Context, c Context, o *DownloadOptions) (bool, error) {
	prompt, _, err := r.InspectSource(ctx, c, o.URL, "download")
	o.preview = prompt
	o.previewed = err == nil
	return prompt != nil && prompt.Count > 1, err
}

func (r *Runner) DownloadConfirm(ctx context.Context, c Context, kind string, o DownloadOptions, confirm PlaylistConfirmFunc) (DownloadResult, error) {
	var result DownloadResult
	if o.PlaylistItems != nil && (o.Playlist || (kind != "download_video" && kind != "download_audio")) {
		return result, ValidationError("Use playlist_items alone with a playlist URL for video or audio downloads.")
	}
	if (confirm != nil || o.PlaylistItems != nil) && (kind == "download_video" || kind == "download_audio") {
		if !o.previewed {
			if _, err := r.PreviewPlaylist(ctx, c, &o); err != nil {
				return result, err
			}
		}
		prompt := o.preview
		if o.PlaylistItems != nil {
			if prompt == nil {
				return result, ValidationError("playlist_items requires a playlist URL.")
			}
			selected, err := prompt.validateSelection(o.PlaylistItems)
			if err != nil {
				return result, err
			}
			o.PlaylistItems = selected
			prompt.Selected = selected
		}
		if confirm != nil && prompt != nil && prompt.Count > 1 {
			items, _, err := confirmPlaylistAction(confirm, *prompt)
			if err != nil {
				return result, err
			}
			result.ConfirmedPlaylist = &ConfirmedPlaylist{Items: items, All: items == nil, source: strings.TrimSpace(o.URL), entries: prompt.Entries}
			o.Playlist = items == nil
			o.PlaylistItems = items
		}
	}
	files, err := r.fetch(ctx, c, kind, o, &result.Existing)
	result.Files = files
	return result, err
}

func (r *Runner) fetch(ctx context.Context, c Context, kind string, o DownloadOptions, reused *[]string) ([]string, error) {
	o.URL = strings.TrimSpace(o.URL)
	if kind == "download_subtitles" {
		if err := ValidateURL(o.URL); err != nil {
			return nil, err
		}
		track, subCtx, err := r.resolveSubtitle(ctx, c, o.URL, o.Lang)
		if err != nil {
			return nil, err
		}
		o.Lang = track.Code
		return r.saveSubtitleWithFallback(ctx, subCtx, o, track.Type, false, reused)
	}
	a, e := o.flags(kind, c)
	if e != nil {
		return nil, e
	}
	var files []string
	var err error
	if kind == "download_section" {
		files, err = r.clip(ctx, c, o, a, reused)
	} else {
		files, err = r.stageYTDLP(ctx, c, a, reused)
	}
	if limit := o.heightLimit(); limit > 0 && (kind == "download_video" || kind == "download_section" && o.MediaType == "video") && Diagnostic(err) == "requested format is not available" {
		constraint := "at or below"
		if o.ExactHeight {
			constraint = "at exactly"
		}
		return nil, ValidationError(fmt.Sprintf("No matching format %s %dp.", constraint, limit))
	}
	if kind == "download_thumbnail" && errors.Is(err, errNoOutput) {
		return nil, &diagnosticError{tool: "yt-dlp", detail: "yt-dlp reported no saved thumbnail file.", cause: err}
	}
	return files, err
}

func (r *Runner) stageYTDLP(ctx context.Context, c Context, args []string, reused *[]string) ([]string, error) {
	return r.stageDownload(ctx, c, func(dir string) error {
		_, err := r.run(ctx, "yt-dlp", dir, args)
		return err
	}, nil, nil, reused)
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
	e = work(dir)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e != nil {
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
