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
	ReencodeFiles             []string
	Output                    string
}

func (r *Runner) ClassicThumbnailConfirm(ctx context.Context, c Context, link string, confirmPlaylist PlaylistConfirmFunc) ([]string, error) {
	if !validURL(link) {
		return nil, errors.New("invalid thumbnail URL")
	}
	items, confirmed, err := r.preflightPlaylist(ctx, c, link, "thumbnail", confirmPlaylist)
	if err != nil {
		return nil, err
	}
	a, e := c.options()
	if e != nil {
		return nil, e
	}
	a = playlistArgs(a, items)
	isThumb := func(name string) bool {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".jpe", ".jfif", ".jxl", ".png", ".webp", ".gif", ".avif",
			".bmp", ".ico", ".image", ".jng", ".svg", ".tif", ".tiff", ".heic", ".heif", ".wbmp":
			return true
		}
		return false
	}
	runThumb := func(dir string, args []string) error {
		_, err := r.run(ctx, "yt-dlp", dir, append(slices.Clone(args), "--write-thumbnail", "--no-write-playlist-metafiles", "--skip-download", "--", link))
		return err
	}
	files, err := r.stageFiles(ctx, c, func(dir string) error {
		return runThumb(dir, a)
	}, func(root *os.Root, dir string, staged []os.DirEntry) ([]string, error) {
		if !confirmed && confirmPlaylist != nil && len(staged) > 1 {
			selected, _, err := confirmPlaylistAction(confirmPlaylist, PlaylistPrompt{
				Action:     "thumbnail",
				Count:      len(staged),
				KnownTotal: true,
			})
			if err != nil {
				return nil, err
			}
			if len(selected) > 0 {
				for _, entry := range staged {
					_ = os.Remove(filepath.Join(dir, entry.Name()))
				}
				if err := runThumb(dir, playlistArgs(slices.Clone(a), selected)); err != nil {
					return nil, err
				}
				staged, err = os.ReadDir(dir)
				if err != nil {
					return nil, err
				}
				if len(staged) == 0 {
					return nil, errNoOutput
				}
			}
		}
		return publishBatch(ctx, root, dir, staged, nil, isThumb, nil)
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

func (r *Runner) ClassicDownloadConfirm(ctx context.Context, c Context, link, code string, saveThumbnail bool, confirmPlaylist PlaylistConfirmFunc) (ClassicFiles, error) {
	var result ClassicFiles
	if !validURL(link) || code != "" && !validClassicSelector(code) {
		return result, errors.New("invalid URL or format selector")
	}
	action := "download"
	if saveThumbnail {
		action = "download-to-reencode"
	}
	items, confirmed, e := r.preflightPlaylist(ctx, c, link, action, confirmPlaylist)
	if e != nil {
		return result, e
	}
	a, e := c.options()
	if e != nil {
		return result, e
	}

	requestedCode := code
	var f Format
	if code != "" {
		if exactFormat.MatchString(code) {
			if len(items) > 0 && items[0] != 1 {
				var m metadata
				m, e = r.metadataAt(ctx, c, link, items[0])
				for _, format := range m.Formats {
					if format.Code == code {
						f = format
						break
					}
				}
			} else {
				f, e = r.classicFormat(ctx, c, link, code)
			}
			if e != nil {
				return result, e
			}
			// yt-dlp treats bare "webm" as a video extension even when
			// the advertised format ID belongs to an audio-only stream.
			if code == "webm" && f.Video == "none" {
				code = "b*[format_id=webm]"
			}
		}
		a = append(a, "--format="+code)
	}
	selection := playlistArgs(slices.Clone(a), items)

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
	plan, entries, e := r.planClassicEntries(ctx, selection, link)
	if e != nil || len(entries) == 0 {
		return result, e
	}
	defer os.RemoveAll(plan)
	multiFormat := len(entries) > 1 && exactFormat.MatchString(requestedCode)
	if !confirmed && confirmPlaylist != nil && len(entries) > 1 {
		prompt := PlaylistPrompt{Action: action, Count: len(entries), KnownTotal: true}
		for i, entry := range entries[:min(len(entries), PlaylistInspectionLimit)] {
			prompt.Entries = append(prompt.Entries, PlaylistEntry{Index: i + 1, Title: entry.name})
		}
		selected, _, e := confirmPlaylistAction(confirmPlaylist, prompt)
		if e != nil {
			return result, e
		}
		if len(selected) > 0 {
			filtered := make([]classicPlanEntry, 0, len(selected))
			for _, index := range selected {
				filtered = append(filtered, entries[index-1])
			}
			entries = filtered
		}
	}
	addReencode := func(name string) {
		if !saveThumbnail || strings.EqualFold(filepath.Ext(name), ".jpg") {
			return
		}
		if !slices.Contains(result.ReencodeFiles, name) {
			result.ReencodeFiles = append(result.ReencodeFiles, name)
		}
	}
	for i, entry := range entries {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		name, info := entry.name, entry.info
		format := f
		if multiFormat {
			format, e = entry.selectedFormat(requestedCode)
			if e != nil {
				return result, e
			}
		}
		args := slices.Clone(a)
		audio := ""
		if format.Extension == "webm" && format.Video == "none" {
			audio = classicAudioCodec(format.Audio)
		}
		if audio != "" {
			args = append(args, "-x", "--audio-format", audio)
		}
		if saveThumbnail {
			args = append(args, "--write-thumbnail", "--convert-thumbnails", "jpg")
		} else if format.Extension != "mhtml" {
			args = append(args, "--embed-thumbnail")
		}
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
					thumbs, ex, e := r.classicTransfer(ctx, c, root, args, info, name, true)
					if e != nil {
						return result, e
					}
					result.Files = append(result.Files, thumbs...)
					result.Existing = append(result.Existing, ex...)
				case err != nil || !st.Mode().IsRegular():
					return result, errors.New("unsafe or inaccessible thumbnail")
				default:
					result.Existing = append(result.Existing, jpg)
				}
			}
			addReencode(final)
			result.Files = append(result.Files, final)
			result.Messages = append(result.Messages, fmt.Sprintf("[download] %s has already been downloaded", final))
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return result, errors.New("unsafe or inaccessible destination")
		}
		// Classic reloads one metadata file per process, so yt-dlp loses the selection order.
		transferCtx := context.WithValue(ctx, transferPositionKey{}, transferPosition{Current: i + 1, Total: len(entries)})
		files, ex, e := r.classicTransfer(transferCtx, c, root, args, info, name, false)
		if e != nil {
			return result, e
		}
		result.Files = append(result.Files, files...)
		result.Existing = append(result.Existing, ex...)
		result.Messages = append(result.Messages, files...)
		for _, file := range files {
			addReencode(file)
		}
	}
	return result, nil
}

func audioExtension(codec string) string {
	if codec == "vorbis" {
		return "ogg"
	}
	return codec
}

type classicPlanEntry struct {
	name string
	info string
}

// Use the local plan rather than applying the first video's codecs to every entry.
func (entry classicPlanEntry) selectedFormat(code string) (Format, error) {
	file, err := os.Open(entry.info)
	if err != nil {
		return Format{}, err
	}
	defer file.Close()
	var info struct {
		Format
		Formats []Format `json:"formats"`
	}
	if err := json.NewDecoder(file).Decode(&info); err != nil {
		return Format{}, err
	}
	if info.Code == code && info.Video != "" && info.Audio != "" {
		return info.Format, nil
	}
	for _, f := range info.Formats {
		if f.Code == code {
			return f, nil
		}
	}
	// Selectors such as bestaudio don't request conversion of the resolved stream.
	return Format{}, nil
}

func (r *Runner) planClassicEntries(ctx context.Context, selection []string, link string) (string, []classicPlanEntry, error) {
	plan, e := os.MkdirTemp("", "vidbutler-plan-")
	if e != nil {
		return "", nil, e
	}
	args := append(slices.Clone(selection), "--skip-download", "--no-simulate", "--no-write-playlist-metafiles", "--write-info-json", "-o", "infojson:%(autonumber)d.%(ext)s", "--print", "%(autonumber)d\t%(filename)j", "--", link)
	data, e := r.run(ctx, "yt-dlp", plan, args)
	if e != nil {
		os.RemoveAll(plan)
		return "", nil, e
	}
	planned := strings.TrimSpace(string(data))
	if planned == "" {
		os.RemoveAll(plan)
		return "", nil, ctx.Err()
	}
	var entries []classicPlanEntry
	for line := range strings.SplitSeq(planned, "\n") {
		if e := ctx.Err(); e != nil {
			os.RemoveAll(plan)
			return "", nil, e
		}
		id, raw, ok := strings.Cut(line, "\t")
		n, err := strconv.Atoi(id)
		var name string
		if !ok || err != nil || n < 1 || json.Unmarshal([]byte(raw), &name) != nil || !validName(name) {
			os.RemoveAll(plan)
			return "", nil, errors.New("invalid planned download filename")
		}
		entries = append(entries, classicPlanEntry{
			name: name,
			info: filepath.Join(plan, strconv.Itoa(n)+".info.json"),
		})
	}
	return plan, entries, nil
}

// forEachClassicEntry keeps extracted metadata private and visits the entries in yt-dlp order.
func (r *Runner) forEachClassicEntry(ctx context.Context, selection []string, link string, visit func(name, info string) error) error {
	plan, entries, e := r.planClassicEntries(ctx, selection, link)
	if e != nil || len(entries) == 0 {
		return e
	}
	defer os.RemoveAll(plan)
	for _, entry := range entries {
		if e := ctx.Err(); e != nil {
			return e
		}
		if err := visit(entry.name, entry.info); err != nil {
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
