package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Format struct {
	Code      string `json:"format_id"`
	Extension string `json:"ext"`
	Height    *int   `json:"height"`
	Width     *int   `json:"width"`
	Audio     string `json:"acodec"`
	Video     string `json:"vcodec"`
}

type FormatListing struct {
	Formats []Format `json:"formats"`
	Table   string   `json:"-"`
}

func (r *Runner) ListFormats(ctx context.Context, c Context, link string) (FormatListing, error) {
	if !validURL(link) {
		return FormatListing{}, errors.New("invalid media URL")
	}
	a, err := c.options()
	if err != nil {
		return FormatListing{}, err
	}
	data, err := r.run(ctx, "yt-dlp", "", append(a, "--playlist-items", "1", "--skip-download", "-F", "--dump-json", "--color", "never", "--", link))
	if err != nil {
		return FormatListing{}, err
	}
	var listing FormatListing
	var table []string
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "{") {
			if json.Unmarshal([]byte(line), &listing) == nil {
				listing.Table = strings.TrimSpace(strings.Join(table, "\n"))
				return listing, nil
			}
		}
		fields := strings.Fields(line)
		if len(table) > 0 || len(fields) > 2 && fields[0] == "ID" && fields[1] == "EXT" {
			table = append(table, line)
		}
	}
	return FormatListing{}, errors.New("yt-dlp did not return format metadata")
}

type metadata struct {
	Info
	DurationString  string                     `json:"duration_string"`
	DurationSeconds *float64                   `json:"duration"`
	Formats         []Format                   `json:"formats"`
	Subtitles       map[string]json.RawMessage `json:"subtitles"`
	Automatic       map[string]json.RawMessage `json:"automatic_captions"`
	Language        string                     `json:"language"`
}

func (r *Runner) metadata(ctx context.Context, c Context, link string) (metadata, error) {
	return r.metadataWithArgs(ctx, c, link)
}

func (r *Runner) metadataWithArgs(ctx context.Context, c Context, link string, extra ...string) (metadata, error) {
	var m metadata
	if !validURL(link) {
		return m, errors.New("invalid media URL")
	}
	a, e := c.options()
	if e != nil {
		return m, e
	}
	a = append(a, extra...)
	// Dump the selected video itself, including when a URL refers only to a playlist.
	data, e := r.run(ctx, "yt-dlp", "", append(a, "--playlist-items", "1", "--skip-download", "--dump-json", "--", link))
	if e != nil {
		return m, e
	}
	e = json.NewDecoder(bytes.NewReader(data)).Decode(&m)
	if errors.Is(e, io.EOF) {
		return m, errors.New("yt-dlp did not return video metadata")
	}
	return m, e
}
func (r *Runner) Formats(ctx context.Context, c Context, link string) ([]Format, error) {
	m, e := r.metadata(ctx, c, link)
	return m.Formats, e
}

func (r *Runner) FormatTable(ctx context.Context, c Context, link string) (string, error) {
	return r.FormatTableConfirm(ctx, c, link, nil)
}

func (r *Runner) FormatTableConfirm(ctx context.Context, c Context, link string, confirmPlaylist PlaylistConfirmFunc) (string, error) {
	if !validURL(link) {
		return "", errors.New("invalid media URL")
	}
	firstOnly, _, err := r.preflightPlaylist(ctx, c, link, "formats", confirmPlaylist)
	if err != nil {
		return "", err
	}
	args, err := c.options()
	if err != nil {
		return "", err
	}
	if firstOnly {
		args = append(args, "--playlist-items", "1")
	}
	data, err := r.run(ctx, "yt-dlp", "", append(args, "--skip-download", "--list-formats", "--color", "never", "--", link))
	if err != nil {
		return "", err
	}
	// Each yt-dlp table starts with an info heading. Discard extractor messages between entries.
	var tables strings.Builder
	count := 0
	inTable := false
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "[info] Available formats for ") {
			if count > 0 {
				tables.WriteByte('\n')
			}
			count++
			inTable = true
		} else if strings.HasPrefix(line, "[") || line == "" {
			inTable = false
		}
		if inTable {
			tables.WriteString(line)
			tables.WriteByte('\n')
		}
	}
	if count == 0 {
		return "", errors.New("yt-dlp did not return a format table")
	}
	table := strings.TrimSuffix(tables.String(), "\n")
	r.formatMu.Lock()
	// The same format ID can have different codecs in different playlist entries.
	r.formatTable, r.formatURL, r.formatContext = "", "", Context{}
	if count == 1 {
		r.formatTable, r.formatURL, r.formatContext = table, link, c
	}
	r.formatMu.Unlock()
	return table, nil
}

func openInput(folder, name string) (*os.File, error) {
	if !validName(name) {
		return nil, ValidateFileHint(name)
	}
	root, e := openFolder(folder)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	st, e := root.Lstat(name)
	if e != nil || !st.Mode().IsRegular() {
		return nil, ValidationError(fmt.Sprintf("No regular file named %q was found in the download folder.", name))
	}
	f, e := root.Open(name)
	if e != nil {
		return nil, e
	}
	pinned, e := f.Stat()
	if e != nil || !os.SameFile(st, pinned) {
		f.Close()
		return nil, errors.New("input file changed")
	}
	return f, nil
}
func inputArgs() []string {
	return []string{"-v", "error", "-protocol_whitelist", "fd", "-format_whitelist", "mov,matroska,webm,mp3,wav,flac,ogg,aac,mpegts,avi,flv,asf", "-i", "fd:"}
}
func resolveMediaFile(folder, hint string) (string, error) {
	hint = strings.TrimSpace(hint)
	if hint != "" {
		if err := ValidateFileHint(hint); err != nil {
			return "", err
		}
		root, err := openFolder(folder)
		if err != nil {
			return "", err
		}
		stat, err := root.Lstat(hint)
		root.Close()
		if err == nil && stat.Mode().IsRegular() {
			return hint, nil
		}
	}
	files, err := folderFiles(folder)
	if err != nil {
		return "", err
	}
	var fallback string
	for _, file := range files {
		if !strings.Contains(strings.ToLower(file.Name), strings.ToLower(hint)) {
			continue
		}
		if file.IsVideo || slices.Contains(audioExtensions, strings.ToLower(filepath.Ext(file.Name))) {
			return file.Name, nil
		}
		if fallback == "" {
			fallback = file.Name
		}
	}
	if hint != "" && fallback != "" {
		return fallback, nil
	}
	if hint == "" {
		return "", ValidationError("No media files were found in the download folder.")
	}
	return "", ValidationError(fmt.Sprintf("No matching media file found for %q in the download folder.", hint))
}

func (r *Runner) Probe(ctx context.Context, c Context, hint string) (json.RawMessage, error) {
	name, err := resolveMediaFile(c.Folder, hint)
	if err != nil {
		return nil, err
	}
	return r.probeFile(ctx, c, name)
}

var errProbeTimeout = errors.New("ffprobe timed out after 15 seconds.")

func (r *Runner) runProbe(ctx context.Context, input *os.File, args []string) ([]byte, error) {
	probeCtx, cancel := context.WithTimeoutCause(ctx, 15*time.Second, errProbeTimeout)
	defer cancel()
	data, err := r.run(probeCtx, "ffprobe", "", append(inputArgs(), args...), input)
	if errors.Is(err, context.DeadlineExceeded) && context.Cause(probeCtx) == errProbeTimeout {
		return nil, &diagnosticError{tool: "ffprobe", detail: errProbeTimeout.Error(), cause: err}
	}
	return data, err
}

func (r *Runner) probeFile(ctx context.Context, c Context, name string) (json.RawMessage, error) {
	f, e := openInput(c.Folder, name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := r.runProbe(ctx, f, []string{"-show_entries", "stream=codec_name,codec_type,width,height,channels,channel_layout,sample_rate,bit_rate,avg_frame_rate,r_frame_rate,display_aspect_ratio,pix_fmt:stream_disposition=attached_pic,still_image,forced,default:stream_tags=language,title:format=duration,size,format_name,bit_rate", "-of", "json"})
	if e == nil && !json.Valid(b) {
		return nil, errors.New("invalid probe output")
	}
	return b, e
}
