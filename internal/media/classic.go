package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var exactFormat = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func validClassicSelector(code string) bool {
	return len(code) > 0 && len(code) <= 256 && code == strings.TrimSpace(code) &&
		!strings.HasPrefix(code, "-") && strings.IndexFunc(code, unicode.IsControl) < 0
}

type ClassicFiles struct {
	Files, Existing, Messages []string
	ReencodeFile              string
	Output                    string
}

func (r *Runner) ClassicThumbnail(ctx context.Context, c Context, link string) ([]string, error) {
	if !validURL(link) {
		return nil, errors.New("invalid thumbnail URL")
	}
	a, e := c.options()
	if e != nil {
		return nil, e
	}
	a = slices.DeleteFunc(a, func(v string) bool { return v == "--no-playlist" })
	a = append(a, "--write-thumbnail", "--no-write-playlist-metafiles", "--skip-download", "--", link)
	files, err := r.stageOutputs(ctx, c, func(dir string) error {
		_, err := r.run(ctx, "yt-dlp", dir, a)
		return err
	}, nil, func(name string) bool {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".jpe", ".jfif", ".jxl", ".png", ".webp", ".gif", ".avif",
			".bmp", ".ico", ".image", ".jng", ".svg", ".tif", ".tiff", ".heic", ".heif", ".wbmp":
			return true
		}
		return false
	})
	// yt-dlp can succeed without writing a file when the video has no thumbnail.
	if errors.Is(err, errNoOutput) {
		return nil, nil
	}
	return files, err
}
func (r *Runner) classicFormat(ctx context.Context, c Context, link, code string) (Format, error) {
	r.formatMu.Lock()
	if r.formatURL == link && r.formatContext == c {
		for _, line := range strings.Split(r.formatTable, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[0] != code {
				continue
			}
			f := Format{Code: code, Extension: fields[1]}
			if _, rest, ok := strings.Cut(line, "audio only"); ok {
				f.Video = "none"
				for _, word := range strings.Fields(rest) {
					if classicAudioCodec(word) != "" {
						f.Audio = word
						break
					}
				}
			}
			r.formatMu.Unlock()
			return f, nil
		}
	}
	r.formatMu.Unlock()
	if r.OnProgress != nil && ctx.Err() == nil {
		// The Classic renderer localizes this catalog key.
		r.OnProgress("detectingFormat")
	}
	formats, e := r.Formats(ctx, c, link)
	for _, f := range formats {
		if f.Code == code {
			return f, e
		}
	}
	return Format{}, e
}

func classicAudioCodec(codec string) string {
	if strings.HasPrefix(codec, "opus") {
		return "opus"
	}
	if strings.HasPrefix(codec, "vorbis") {
		return "vorbis"
	}
	return ""
}

func (r *Runner) ClassicDownload(ctx context.Context, c Context, link, code string, saveThumbnail bool) (ClassicFiles, error) {
	var result ClassicFiles
	if !validURL(link) || code != "" && !validClassicSelector(code) {
		return result, errors.New("invalid URL or format selector")
	}
	a, e := c.options()
	if e != nil {
		return result, e
	}
	a = slices.DeleteFunc(a, func(v string) bool { return v == "--no-playlist" })
	var f Format
	if code != "" {
		a = append(a, "--format="+code)
		if exactFormat.MatchString(code) {
			f, e = r.classicFormat(ctx, c, link, code)
			if e != nil {
				return result, e
			}
		}
	}
	selection := slices.Clone(a)
	audio := ""
	if f.Extension == "webm" && f.Video == "none" {
		audio = classicAudioCodec(f.Audio)
	}
	if audio != "" {
		a = append(a, "-x", "--audio-format", audio)
	}
	if saveThumbnail {
		a = append(a, "--write-thumbnail", "--convert-thumbnails", "jpg")
	} else if f.Extension != "mhtml" {
		a = append(a, "--embed-thumbnail")
	}
	// Resolve filenames once with yt-dlp. Reuse its extracted metadata for the actual
	// transfer so existing files can be skipped without exposing the folder to a child.
	root, e := openFolder(c.Folder)
	if e != nil {
		return result, e
	}
	defer root.Close()
	if !r.mu.TryLock() {
		return result, errors.New("a media operation is already running")
	}
	defer r.mu.Unlock()
	e = r.forEachClassicEntry(ctx, selection, link, func(name, info string) error {
		final := name
		if audio != "" {
			final = strings.TrimSuffix(name, filepath.Ext(name)) + "." + audioExtension(audio)
		}
		st, err := root.Lstat(final)
		if err == nil && st.Mode().IsRegular() {
			result.Existing = append(result.Existing, final)
			if saveThumbnail {
				jpg := strings.TrimSuffix(name, filepath.Ext(name)) + ".jpg"
				st, err := root.Lstat(jpg)
				switch {
				case errors.Is(err, os.ErrNotExist):
					thumbs, ex, e := r.classicTransfer(ctx, c, root, a, info, name, true)
					if e != nil {
						return e
					}
					result.Files = append(result.Files, thumbs...)
					result.Existing = append(result.Existing, ex...)
				case err != nil || !st.Mode().IsRegular():
					return errors.New("unsafe or inaccessible thumbnail")
				default:
					result.Existing = append(result.Existing, jpg)
				}
			}
			if saveThumbnail {
				result.ReencodeFile = final
			}
			result.Files = append(result.Files, final)
			result.Messages = append(result.Messages, fmt.Sprintf("[download] %s has already been downloaded", final))
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return errors.New("unsafe or inaccessible destination")
		}
		files, ex, e := r.classicTransfer(ctx, c, root, a, info, name, false)
		if e != nil {
			return e
		}
		result.Files = append(result.Files, files...)
		result.Existing = append(result.Existing, ex...)
		result.Messages = append(result.Messages, files...)
		if saveThumbnail {
			for _, file := range files {
				if !strings.EqualFold(filepath.Ext(file), ".jpg") {
					result.ReencodeFile = file
				}
			}
		}
		return nil
	})
	return result, e
}

func audioExtension(codec string) string {
	if codec == "vorbis" {
		return "ogg"
	}
	return codec
}

// forEachClassicEntry keeps extracted metadata private and visits the entries in yt-dlp order.
func (r *Runner) forEachClassicEntry(ctx context.Context, selection []string, link string, visit func(name, info string) error) error {
	plan, e := os.MkdirTemp("", "vidbutler-plan-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(plan)
	args := append(slices.Clone(selection), "--skip-download", "--no-simulate", "--no-write-playlist-metafiles", "--write-info-json", "-o", "infojson:%(autonumber)d.%(ext)s", "--print", "%(autonumber)d\t%(filename)j", "--", link)
	data, e := r.run(ctx, "yt-dlp", plan, args)
	if e != nil {
		return e
	}
	planned := strings.TrimSpace(string(data))
	if planned == "" {
		return ctx.Err()
	}
	for line := range strings.SplitSeq(planned, "\n") {
		if e := ctx.Err(); e != nil {
			return e
		}
		id, raw, ok := strings.Cut(line, "\t")
		n, err := strconv.Atoi(id)
		var name string
		if !ok || err != nil || n < 1 || json.Unmarshal([]byte(raw), &name) != nil || !validName(name) {
			return errors.New("invalid planned download filename")
		}
		if err := visit(name, filepath.Join(plan, strconv.Itoa(n)+".info.json")); err != nil {
			return err
		}
	}
	return nil
}

// Resume only yt-dlp partials belonging to this planned name. A private copy
// prevents writes through links in the destination folder.
func (r *Runner) classicTransfer(ctx context.Context, c Context, root *os.Root, args []string, info, name string, thumbnailOnly bool) ([]string, []string, error) {
	dir, e := os.MkdirTemp(c.Folder, ".vidbutler-")
	if e != nil {
		return nil, nil, e
	}
	defer os.RemoveAll(dir)
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	part := regexp.MustCompile("^" + regexp.QuoteMeta(stem) + `(?:\.f[A-Za-z0-9_-]+)?\.[A-Za-z0-9]+\.(?:part(?:-Frag[0-9]+)?|ytdl)$`)
	entries, e := os.ReadDir(c.Folder)
	if e != nil {
		return nil, nil, e
	}
	resumed := map[string]os.FileInfo{}
	for _, entry := range entries {
		n := entry.Name()
		if thumbnailOnly || !part.MatchString(n) || !entry.Type().IsRegular() {
			continue
		}
		src, e := openInput(c.Folder, n)
		if e != nil {
			return nil, nil, e
		}
		st, e := src.Stat()
		if e == nil {
			e = copyPrivate(src, filepath.Join(dir, n))
		}
		src.Close()
		if e != nil {
			return nil, nil, e
		}
		resumed[n] = st
	}
	if thumbnailOnly {
		args = append(slices.Clone(args), "--skip-download")
	}
	_, runErr := r.run(ctx, "yt-dlp", dir, append(slices.Clone(args), "--load-info-json", info))
	entries, e = os.ReadDir(dir)
	if e != nil {
		return nil, nil, e
	}
	if runErr != nil {
		for _, entry := range entries {
			n := entry.Name()
			if !entry.Type().IsRegular() || !part.MatchString(n) {
				continue
			}
			staged := filepath.Join(filepath.Base(dir), n)
			if _, e := statStagedOutput(root, staged); e != nil {
				if errors.Is(e, errNoOutput) {
					continue
				}
				return nil, nil, e
			}
			if old := resumed[n]; old != nil {
				now, e := root.Lstat(n)
				if e == nil && os.SameFile(old, now) {
					if e = root.Rename(staged, n); e != nil {
						return nil, nil, e
					}
				}
			} else if _, e = publish(context.WithoutCancel(ctx), root, dir, n); e != nil {
				return nil, nil, e
			}
		}
		return nil, nil, runErr
	}
	var files, existing []string
	created := map[string]os.FileInfo{}
	for _, entry := range entries {
		n := entry.Name()
		if part.MatchString(n) && resumed[n] != nil {
			delete(resumed, n)
			continue
		}
		if !entry.Type().IsRegular() || !validName(n) || part.MatchString(n) || (thumbnailOnly && filepath.Ext(n) != ".jpg") {
			e = errors.New("unexpected download output")
		} else {
			var st os.FileInfo
			st, e = publish(ctx, root, dir, n)
			if e == nil {
				created[n] = st
			} else if errors.Is(e, os.ErrExist) && n != name {
				// A previous download may have left the same thumbnail.
				if st, err := root.Lstat(n); err == nil && st.Mode().IsRegular() && filepath.Ext(n) == ".jpg" {
					e = nil
					existing = append(existing, n)
				}
			}
		}
		if e != nil {
			for n, st := range created {
				removeSame(root, n, st)
			}
			return nil, nil, e
		}
		files = append(files, n)
	}
	if !thumbnailOnly && len(files) == 0 {
		return nil, nil, errors.New("no download produced")
	}
	for n, st := range resumed {
		removeSame(root, n, st)
	}
	return files, existing, nil
}

func copyPrivate(src *os.File, path string) error {
	dst, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = io.Copy(dst, src)
	return errors.Join(e, dst.Close())
}
