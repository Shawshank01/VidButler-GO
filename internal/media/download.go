package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	if total > 9e9 {
		return 0, errors.New("timestamp too large")
	}
	return total, nil
}
func (o DownloadOptions) flags(kind string, c Context) ([]string, error) {
	if !validURL(o.URL) {
		return nil, errors.New("invalid media URL")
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
	template := "%(title).120B [%(id).40B]"
	if kind == "download_section" {
		if strings.HasPrefix(c.Proxy, "socks") || o.Playlist {
			return nil, errors.New("unsupported clip settings")
		}
		start, e := seconds(o.Start)
		if e != nil {
			return nil, e
		}
		end, e := seconds(o.End)
		if e != nil || end <= start {
			return nil, errors.New("invalid clip range")
		}
		span := fmt.Sprintf("%g-%g", start, end)
		template += " [clip " + span + "]"
		a = append(a, "--download-sections", "*"+span, "--force-keyframes-at-cuts", "--match-filters", fmt.Sprintf("duration>=?%fs", end))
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
	case "download_video":
		container := o.Container
		if container == "" {
			container = "mp4"
		}
		if !slices.Contains([]string{"mp4", "mkv", "webm"}, container) {
			return nil, errors.New("invalid container")
		}
		filter := ""
		for _, height := range []int{o.Height, o.MaxHeight} {
			if height != 0 && (height < 144 || height > 4320) {
				return nil, errors.New("invalid resolution")
			}
		}
		if o.Height > 0 {
			filter = fmt.Sprintf("[height=%d]", o.Height)
			template += fmt.Sprintf(" [%dp]", o.Height)
		} else if o.MaxHeight > 0 {
			filter = fmt.Sprintf("[height<=%d]", o.MaxHeight)
		}
		selector := "bv*" + filter + "+ba/b" + filter
		if container == "mp4" && filter == "" {
			selector = "bv*[vcodec^=avc]+ba[acodec^=mp4a]/bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/bv*+ba/b"
		}
		if o.FormatCode != "" {
			if !formatCode.MatchString(o.FormatCode) {
				return nil, errors.New("invalid format code")
			}
			selector = o.FormatCode
		}
		if o.Compatible {
			if container != "mp4" || o.FormatCode != "" {
				return nil, errors.New("incompatible format options")
			}
			selector = "bv*[vcodec^=avc]" + filter + "+ba[acodec^=mp4a]/b[vcodec^=avc][acodec^=mp4a]" + filter
		}
		if container == "mp4" && filter != "" && !o.Compatible && o.FormatCode == "" {
			a = append(a, "-f", selector, "--merge-output-format", "mp4/mkv", "--format-sort", "res,vcodec:h264,ext:mp4:m4a")
		} else {
			a = append(a, "-f", selector, "--merge-output-format", container, "--remux-video", container)
		}
		if o.MediaType == "" && container != "webm" {
			a = append(a, "--convert-thumbnails", "jpg", "--embed-thumbnail")
		}
	case "download_thumbnail":
		a = append(a, "--write-thumbnail", "--skip-download")
	case "download_subtitles":
		if !language.MatchString(o.Lang) {
			return nil, errors.New("invalid caption language")
		}
		a = append(a, "--write-subs", "--write-auto-subs", "--sub-langs", "^"+o.Lang+"$", "--skip-download", "--convert-subs", "vtt")
	default:
		return nil, errors.New("unknown media operation")
	}
	return append(a, "--restrict-filenames", "-o", template+".%(ext)s", "--", o.URL), nil
}
func (r *Runner) Fetch(ctx context.Context, c Context, kind string, o DownloadOptions) ([]string, error) {
	a, e := o.flags(kind, c)
	if e != nil {
		return nil, e
	}
	if kind == "download_section" {
		return r.clip(ctx, c, o, a)
	}
	return r.stage(ctx, c, func(dir string) error { _, e := r.run(ctx, "yt-dlp", dir, a); return e })
}

// Stage in the destination filesystem. Link publishes without replacing existing files.
func (r *Runner) stage(ctx context.Context, c Context, work func(string) error) ([]string, error) {
	return r.stageReplacing(ctx, c, work, nil)
}

// Only an explicitly requested MP4 re-encode may replace its pinned input.
func (r *Runner) stageReplacing(ctx context.Context, c Context, work func(string) error, original *os.FileInfo) ([]string, error) {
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
		return nil, errors.New("no file produced")
	}
	if original != nil && *original != nil {
		if len(files) != 1 || !files[0].Type().IsRegular() || files[0].Name() != (*original).Name() {
			return nil, errors.New("unexpected re-encode output")
		}
		name := files[0].Name()
		current, e := root.Lstat(name)
		if e != nil || !os.SameFile(current, *original) {
			return nil, errors.New("source file changed during re-encode")
		}
		if e = root.Rename(filepath.Join(filepath.Base(dir), name), name); e != nil {
			return nil, e
		}
		return []string{name}, nil
	}
	for _, f := range files {
		if !f.Type().IsRegular() || !validName(f.Name()) {
			return nil, errors.New("unexpected output")
		}
		if _, e = root.Lstat(f.Name()); !errors.Is(e, os.ErrNotExist) {
			return nil, errors.New("destination already exists or is inaccessible")
		}
	}
	var saved []string
	created := map[string]os.FileInfo{}
	for _, f := range files {
		name := f.Name()
		var st os.FileInfo
		e = ctx.Err()
		if e == nil {
			st, e = publish(ctx, root, dir, name)
		}
		if e != nil {
			for n, info := range created {
				removeSame(root, n, info)
			}
			return nil, e
		}
		saved = append(saved, name)
		created[name] = st
	}
	return saved, nil
}
