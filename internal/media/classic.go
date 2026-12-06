package media

import (
	"context"
	"errors"
)

// Classic's custom-format action keeps the chosen container and extracts audio-only WebM tracks.
func (r *Runner) ClassicDownload(ctx context.Context, c Context, link, code string, saveThumbnail bool) ([]string, error) {
	if !validURL(link) || (code != "" && !formatCode.MatchString(code)) {
		return nil, errors.New("invalid URL or format code")
	}
	a, e := c.options()
	if e != nil {
		return nil, e
	}
	image := false
	if code != "" {
		a = append(a, "-f", code)
		formats, e := r.Formats(ctx, c, link)
		if e != nil {
			return nil, e
		}
		for _, f := range formats {
			if f.Code != code {
				continue
			}
			image = f.Extension == "mhtml"
			if f.Extension == "webm" && f.Video == "none" && (f.Audio == "opus" || f.Audio == "vorbis") {
				a = append(a, "-x", "--audio-format", f.Audio)
			}
			break
		}
	}
	if saveThumbnail {
		a = append(a, "--write-thumbnail", "--convert-thumbnails", "jpg")
	} else if !image {
		a = append(a, "--embed-thumbnail")
	}
	return r.stage(ctx, c, func(dir string) error {
		_, e := r.run(ctx, "yt-dlp", dir, append(a, "--playlist-items", "1", "--restrict-filenames", "-o", "%(title).120B [%(id).40B].%(ext)s", "--", link))
		return e
	})
}
