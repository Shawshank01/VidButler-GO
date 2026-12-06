package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func (r *Runner) Reencode(ctx context.Context, c Context, name string) (string, error) {
	var original os.FileInfo
	files, e := r.stageReplacing(ctx, c, func(dir string) error {
		input, e := openInput(c.Folder, name)
		if e != nil {
			return e
		}
		defer input.Close()
		out := strings.TrimSuffix(name, filepath.Ext(name)) + ".mp4"
		if strings.EqualFold(filepath.Ext(name), ".mp4") {
			out = name
			original, e = input.Stat()
			if e != nil {
				return e
			}
		}
		_, e = r.run(ctx, "ffmpeg", dir, append(inputArgs(), "-map", "0:v:0", "-map", "0:a:0?", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+faststart", "-n", filepath.Join(dir, out)), input)
		return e
	}, &original)
	if e != nil {
		return "", e
	}
	return files[0], nil
}
func (r *Runner) Hardsub(ctx context.Context, c Context, link, lang, codec, position string) ([]string, error) {
	if !language.MatchString(lang) || !validURL(link) {
		return nil, errors.New("invalid subtitle or URL")
	}
	encoder := "libx264"
	switch codec {
	case "", "h264":
	case "hevc":
		encoder = "libx265"
	default:
		return nil, errors.New("invalid codec")
	}
	filter := "subtitles=caption.vtt"
	switch position {
	case "", "bottom":
	case "top":
		filter += ":force_style='Alignment=8'"
	default:
		return nil, errors.New("invalid subtitle position")
	}
	return r.stage(ctx, c, func(dir string) error {
		name, e := r.caption(ctx, c, link, lang, dir)
		if e != nil {
			return e
		}
		if e = os.Rename(filepath.Join(dir, name), filepath.Join(dir, "caption.vtt")); e != nil {
			return e
		}
		a, e := c.options()
		if e != nil {
			return e
		}
		_, e = r.run(ctx, "yt-dlp", dir, append(a, "--playlist-items", "1", "--restrict-filenames", "--remux-video", "mkv", "-o", "%(title).120B [%(id).40B].%(ext)s", "--", link))
		if e != nil {
			return e
		}
		files, e := os.ReadDir(dir)
		if e != nil {
			return e
		}
		var input string
		for _, f := range files {
			if f.Name() != "caption.vtt" && f.Type().IsRegular() && validName(f.Name()) {
				input = f.Name()
			}
		}
		if input == "" {
			return errors.New("missing downloaded video")
		}
		stem := strings.TrimSuffix(input, filepath.Ext(input))
		f, e := openInput(dir, input)
		if e != nil {
			return e
		}
		defer f.Close()
		_, e = r.run(ctx, "ffmpeg", dir, append(inputArgs(), "-vf", filter, "-c:v", encoder, "-c:a", "aac", "-n", filepath.Join(dir, stem+" [sub].mp4")), f)
		if e != nil {
			return e
		}
		return os.Rename(filepath.Join(dir, "caption.vtt"), filepath.Join(dir, stem+"."+lang+".vtt"))
	})
}
