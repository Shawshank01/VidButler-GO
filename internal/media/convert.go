package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrReplaceCancelled = errors.New("replacement cancelled by user")

func (r *Runner) Reencode(ctx context.Context, c Context, name string) (string, error) {
	out, _, e := r.reencode(ctx, c, name, false, nil)
	return out, e
}
func (r *Runner) ClassicReencode(ctx context.Context, c Context, name string) (string, os.FileInfo, error) {
	return r.ClassicReencodeConfirm(ctx, c, name, nil)
}
func (r *Runner) ClassicReencodeConfirm(ctx context.Context, c Context, name string, confirmReplace func(string) (bool, error)) (string, os.FileInfo, error) {
	return r.reencode(ctx, c, name, true, confirmReplace)
}

type ReencodeItemResult struct {
	Input  string
	Output string
	Cover  os.FileInfo
}

func (r *Runner) ClassicReencodeBatchConfirm(ctx context.Context, c Context, names []string, confirmReplace func(string) (bool, error)) ([]ReencodeItemResult, error) {
	unique := make([]string, 0, len(names))
	for _, name := range names {
		if !slices.Contains(unique, name) {
			unique = append(unique, name)
		}
	}
	results := make([]ReencodeItemResult, 0, len(unique))
	for i, name := range unique {
		if len(unique) > 1 && r.OnProgress != nil && ctx.Err() == nil {
			r.OnProgress(fmt.Sprintf("reencodingItem\t%d\t%d\t%s", i+1, len(unique), name))
		}
		out, cover, err := r.reencode(ctx, c, name, true, confirmReplace)
		if err != nil {
			return results, err
		}
		results = append(results, ReencodeItemResult{
			Input:  name,
			Output: out,
			Cover:  cover,
		})
	}
	return results, nil
}
func (r *Runner) reencode(ctx context.Context, c Context, name string, replaceOutput bool, confirmReplace func(string) (bool, error)) (string, os.FileInfo, error) {
	var original, cover os.FileInfo
	files, e := r.stageOutputs(ctx, c, func(dir string) error {
		input, e := openInput(c.Folder, name)
		if e != nil {
			return e
		}
		defer input.Close()
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		out := stem + ".mp4"
		sameFile := strings.EqualFold(filepath.Ext(name), ".mp4")
		if sameFile {
			out = name
			original, e = input.Stat()
			if e != nil {
				return e
			}
		}
		var art string
		root, e := openFolder(c.Folder)
		if e != nil {
			return e
		}
		defer root.Close()
		if !sameFile && replaceOutput {
			if e = confirmExistingReplacement(&original, root, out, confirmReplace); e != nil {
				return e
			}
		}
		for _, ext := range []string{".jpg", ".jpeg", ".webp", ".png"} {
			coverName := stem + ext
			if _, e = root.Lstat(coverName); errors.Is(e, os.ErrNotExist) {
				continue
			} else if e != nil {
				return e
			}
			src, e := openInput(c.Folder, coverName)
			if e != nil {
				return e
			}
			defer src.Close()
			cover, e = src.Stat()
			if e != nil {
				return e
			}
			art = filepath.Join(dir, "cover"+ext)
			if e = copyPrivate(src, art); e != nil {
				return e
			}
			defer os.Remove(art)
			break
		}
		return r.encodeClassic(ctx, dir, input, out, art, "", "", "")
	}, &original, nil)
	if e != nil {
		return "", nil, e
	}
	return files[0], cover, nil
}

func (r *Runner) Hardsub(ctx context.Context, c Context, link, lang, codec, position string) ([]string, error) {
	result, err := r.HardsubResult(ctx, c, link, lang, codec, position)
	return result.Files, err
}

func (r *Runner) HardsubResult(ctx context.Context, c Context, link, lang, codec, position string) (ClassicFiles, error) {
	return r.hardsubTrack(ctx, c, link, lang, codec, position, nil)
}

func (r *Runner) hardsubTrack(ctx context.Context, c Context, link, lang, codec, position string, output *string) (ClassicFiles, error) {
	track, _, err := r.resolveSubtitle(ctx, c, link, lang)
	if err != nil {
		return ClassicFiles{}, err
	}
	return r.hardsubResult(ctx, c, link, track.Code, track.Type, codec, position, false, nil, output)
}

func (r *Runner) FFmpegSupportsSubtitles(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	output, err := r.run(ctx, "ffmpeg", "", []string{"-hide_banner", "-filters"})
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[1] == "subtitles" && fields[2] == "V->V" {
			return true, nil
		}
	}
	return false, nil
}

var errMissingSubtitlesFilter = errors.New(`hardsubbing requires an FFmpeg build with libass support (missing "subtitles" filter)`)

func (r *Runner) ClassicHardsub(ctx context.Context, c Context, link, lang, kind, codec, position string) ([]string, error) {
	res, err := r.ClassicHardsubResult(ctx, c, link, lang, kind, codec, position)
	return res.Files, err
}

func (r *Runner) ClassicHardsubResult(ctx context.Context, c Context, link, lang, kind, codec, position string) (ClassicFiles, error) {
	return r.ClassicHardsubConfirm(ctx, c, link, lang, kind, codec, position, nil)
}

func (r *Runner) ClassicHardsubConfirm(ctx context.Context, c Context, link, lang, kind, codec, position string, confirmReplace func(string) (bool, error)) (ClassicFiles, error) {
	return r.hardsubResult(ctx, c, link, lang, kind, codec, position, true, confirmReplace, nil)
}

func (r *Runner) hardsubResult(ctx context.Context, c Context, link, lang, kind, codec, position string, replace bool, confirmReplace func(string) (bool, error), output *string) (ClassicFiles, error) {
	if !language.MatchString(lang) || !validURL(link) {
		return ClassicFiles{}, errors.New("invalid subtitle or URL")
	}
	if codec == "" {
		codec = "h264"
	}
	if codec != "h264" && codec != "hevc" {
		return ClassicFiles{}, errors.New("invalid codec")
	}
	if position != "" && position != "bottom" && position != "top" {
		return ClassicFiles{}, errors.New("invalid subtitle position")
	}
	a, e := subtitleArgs(c, link, lang, kind)
	if e != nil {
		return ClassicFiles{}, e
	}
	supported, err := r.FFmpegSupportsSubtitles(ctx)
	if err != nil {
		return ClassicFiles{}, fmt.Errorf("could not check FFmpeg subtitles support: %w", err)
	}
	if !supported {
		if runtime.GOOS == "darwin" {
			return ClassicFiles{}, fmt.Errorf("%w\nFor system FFmpeg on macOS:\nMacPorts: sudo port install ffmpeg\nHomebrew: brew install ffmpeg-full", errMissingSubtitlesFilter)
		}
		return ClassicFiles{}, errMissingSubtitlesFilter
	}
	var original os.FileInfo
	var existing []string
	var finished string
	var pinned *os.FileInfo
	if replace {
		pinned = &original
	}
	files, err := r.stageFiles(ctx, c, func(dir string) error {
		selection, e := c.options()
		if e != nil {
			return e
		}
		selection = append(selection, youtubeSubtitleArgs(link)...)
		selection = append(selection, "--playlist-items", "1", "-f", "bestvideo+bestaudio/best")
		return r.forEachClassicEntry(ctx, selection, link, func(name, info string) error {
			return r.hardsubEntry(ctx, c, dir, link, name, info, lang, kind, codec, position, a, pinned, confirmReplace, &existing, &finished)
		})
	}, func(root *os.Root, dir string, files []os.DirEntry) ([]string, error) {
		if replace {
			return publishOutputs(ctx, root, dir, files, pinned, nil)
		}
		return publishHardsubFiles(ctx, root, dir, files, finished, &existing)
	})
	if err != nil {
		return ClassicFiles{}, err
	}
	if output != nil {
		*output = finished
	}
	return ClassicFiles{Files: files, Existing: existing, Output: finished}, nil
}

func scanHardsubDir(dir string, hasInput bool, name string) (video, art, sub string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", "", err
	}
	if hasInput {
		video = name
	}
	for _, f := range entries {
		if !f.Type().IsRegular() || !validName(f.Name()) {
			return "", "", "", errors.New("unexpected downloaded file")
		}
		switch filepath.Ext(f.Name()) {
		case ".vtt":
			sub = f.Name()
		case ".jpg":
			art = filepath.Join(dir, f.Name())
		default:
			if video != "" {
				return "", "", "", errors.New("ambiguous downloaded video")
			}
			video = f.Name()
		}
	}
	return video, art, sub, nil
}

func (r *Runner) hardsubEntry(ctx context.Context, c Context, dir, link, name, info, lang, kind, codec, position string, a []string, original *os.FileInfo, confirmReplace func(string) (bool, error), existing *[]string, output *string) error {
	var input *os.File
	var root *os.Root
	var checkedOut string
	if original != nil {
		// Classic reuses a pinned video and stages private copies of local sidecars.
		var e error
		root, e = openFolder(c.Folder)
		if e != nil {
			return e
		}
		defer root.Close()
		checkedOut = hardsubOutputName(name, lang, codec, position)
		if e = confirmExistingReplacement(original, root, checkedOut, confirmReplace); e != nil {
			return e
		}
		if _, err := root.Lstat(name); err == nil {
			input, e = openInput(c.Folder, name)
			if e != nil {
				return e
			}
			defer input.Close()
			*existing = append(*existing, name)
			a = append(a, "--skip-download")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		for _, n := range []string{stem + "." + lang + ".vtt", stem + ".jpg"} {
			if _, e := root.Lstat(n); errors.Is(e, os.ErrNotExist) {
				continue
			} else if e != nil {
				return e
			}
			src, e := openInput(c.Folder, n)
			if e != nil {
				return e
			}
			dst := filepath.Join(dir, n)
			e = copyPrivate(src, dst)
			src.Close()
			if e != nil {
				return e
			}
			defer os.Remove(dst)
			*existing = append(*existing, n)
		}
	}
	_, e := r.run(ctx, "yt-dlp", dir, append(a, "-f", "bestvideo+bestaudio/best", "--write-thumbnail", "--convert-thumbnails", "jpg", "--no-overwrites", "--load-info-json", info))
	if e != nil {
		return e
	}
	video, art, sub, e := scanHardsubDir(dir, input != nil, name)
	if e != nil {
		return e
	}
	if video != "" && sub == "" && isYouTubeURL(link) && c.Browser != "" {
		noCookies := c
		noCookies.Browser = ""
		if subArgs, subErr := subtitleArgs(noCookies, link, lang, kind); subErr == nil {
			if _, subRunErr := r.run(ctx, "yt-dlp", dir, append(subArgs, "--skip-download", "--", link)); subRunErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
			} else if video, art, sub, e = scanHardsubDir(dir, input != nil, name); e != nil {
				return e
			}
		}
	}
	if video == "" || sub == "" {
		return errors.New("missing downloaded video or subtitle")
	}
	if input == nil {
		input, e = openInput(dir, video)
		if e != nil {
			return e
		}
		defer input.Close()
	}
	// The filter parser sees only a fixed path, regardless of the video title.
	scratch, e := os.MkdirTemp(dir, ".captions-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(scratch)
	alias := filepath.Join(scratch, "caption.vtt")
	if e = os.Rename(filepath.Join(dir, sub), alias); e != nil {
		return e
	}
	out := hardsubOutputName(video, lang, codec, position)
	if original != nil && out != checkedOut {
		if e = confirmExistingReplacement(original, root, out, confirmReplace); e != nil {
			return e
		}
	}
	if e = r.encodeClassic(ctx, scratch, input, filepath.Join(dir, out), art, "caption.vtt", codec, position); e != nil {
		return e
	}
	*output = out
	return os.Rename(alias, filepath.Join(dir, sub))
}

func hardsubOutputName(video, lang, codec, position string) string {
	suffix := "_" + lang + "_" + strings.ToUpper(codec)
	if position == "top" {
		suffix += "_TOP"
	}
	suffix += ".mp4"
	stem := strings.TrimSuffix(video, filepath.Ext(video))
	if maxStem := 255 - len(suffix); len(stem) > maxStem {
		for len(stem) > maxStem {
			_, size := utf8.DecodeLastRuneInString(stem)
			stem = stem[:len(stem)-size]
		}
	}
	return stem + suffix
}

func confirmExistingReplacement(original *os.FileInfo, root *os.Root, out string, confirmReplace func(string) (bool, error)) error {
	st, err := existingConversionOutput(root, out)
	if err != nil {
		return err
	}
	*original = st
	if st != nil && confirmReplace != nil {
		ok, err := confirmReplace(out)
		if err != nil {
			return err
		}
		if !ok {
			return ErrReplaceCancelled
		}
	}
	return nil
}

func existingConversionOutput(root *os.Root, name string) (os.FileInfo, error) {
	st, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("expected a regular conversion destination")
	}
	return st, nil
}

func (r *Runner) encodeClassic(ctx context.Context, dir string, input *os.File, out, art, sub, codec, position string) error {
	data, e := r.runProbe(ctx, input, []string{"-select_streams", "V:0", "-show_entries", "stream=width,height:format=duration", "-of", "json"})
	if e != nil {
		return e
	}
	var meta struct {
		Streams []struct{ Width, Height int }
		Format  struct{ Duration string }
	}
	if e = json.Unmarshal(data, &meta); e != nil {
		return e
	}
	duration, _ := strconv.ParseFloat(meta.Format.Duration, 64)
	height := 720
	if len(meta.Streams) > 0 {
		height = min(meta.Streams[0].Width, meta.Streams[0].Height, 4320)
	}
	softwareEncoder, videoTag, bitrate := "libx264", "avc1", clipBitrate(height)
	if codec == "hevc" {
		softwareEncoder, videoTag = "libx265", "hvc1"
		kb, _ := strconv.Atoi(strings.TrimSuffix(bitrate, "k"))
		bitrate = strconv.Itoa(kb*3/5) + "k"
	}
	hw := sub != "" && runtime.GOOS == "darwin"
	audio := "libfdk_aac"
	if runtime.GOOS == "darwin" {
		audio = "aac_at"
	}
	coverFormat, coverEncoder := "mjpeg", "copy"
	switch filepath.Ext(art) {
	case ".png":
		coverFormat = "png_pipe"
	case ".webp":
		coverFormat, coverEncoder = "webp_pipe", "mjpeg"
	}
	for {
		if _, e = input.Seek(0, 0); e != nil {
			return e
		}
		a := inputArgs()
		if art != "" {
			a = append(a, "-protocol_whitelist", "file", "-f", coverFormat, "-i", art)
		}
		a = append(a, "-map", "0:V:0", "-map", "0:a:0?")
		if sub == "" {
			a = append(a, "-c:v:0", "libx264", "-crf:v:0", "22", "-preset:v:0", "veryslow", "-tag:v:0", "avc1")
		} else {
			font := "DejaVu Sans"
			switch runtime.GOOS {
			case "darwin":
				font = "Hiragino Sans GB"
			case "windows":
				font = "Microsoft YaHei"
			}
			align := "2"
			if position == "top" {
				align = "6"
			}
			filter := "subtitles=caption.vtt:force_style='FontName=" + font + ",Alignment=" + align + "'"
			enc := softwareEncoder
			if codec == "hevc" {
				a = append(a, "-pix_fmt:v:0", "p010le")
			}
			if hw {
				enc = codec + "_videotoolbox"
				a = append(a, "-allow_sw:v:0", "1")
			} else {
				// Both software encoders need even dimensions for 4:2:0 chroma.
				filter = "pad=ceil(iw/2)*2:ceil(ih/2)*2," + filter
				if enc == "libx264" {
					a = append(a, "-pix_fmt:v:0", "yuv420p")
				}
			}
			a = append(a, "-filter:v:0", filter, "-c:v:0", enc, "-tag:v:0", videoTag, "-b:v:0", bitrate)
			a = append(a, "-abort_on", "empty_output_stream")
		}
		a = append(a, "-c:a", audio, "-b:a", "128k")
		if audio == "aac_at" {
			a = append(a, "-aac_at_mode", "cvbr")
		}
		if art != "" {
			a = append(a, "-map", "1:v:0", "-c:v:1", coverEncoder, "-disposition:v:1", "attached_pic")
		}
		if !filepath.IsAbs(out) {
			out = filepath.Join(dir, out)
		}
		_, e = r.run(context.WithValue(ctx, encodeDuration{}, duration), "ffmpeg", dir, append(a, "-movflags", "+faststart", "-y", out), input)
		switch {
		case hw && errors.Is(e, errVideoEncoder):
			hw = false
			if r.OnProgress != nil && ctx.Err() == nil {
				r.OnProgress(fmt.Sprintf("VideoToolbox failed. Retrying with the software encoder %s, which may take longer.", softwareEncoder))
			}
		case audio != "aac" && errors.Is(e, errAudioEncoder):
			if audio == "aac_at" {
				audio = "libfdk_aac"
			} else {
				audio = "aac"
			}
		default:
			return e
		}
	}
}
