package media

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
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
	data, err := r.run(ctx, "yt-dlp", "", append(a, "--playlist-items", "1", "--skip-download", "-F", "-J", "--color", "never", "--", link))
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
	Formats   []Format                   `json:"formats"`
	Subtitles map[string]json.RawMessage `json:"subtitles"`
	Automatic map[string]json.RawMessage `json:"automatic_captions"`
	Language  string                     `json:"language"`
}

func (r *Runner) metadata(ctx context.Context, c Context, link string) (metadata, error) {
	var m metadata
	if !validURL(link) {
		return m, errors.New("invalid media URL")
	}
	a, e := c.options()
	if e != nil {
		return m, e
	}
	data, e := r.run(ctx, "yt-dlp", "", append(a, "--playlist-items", "1", "--skip-download", "--dump-single-json", "--", link))
	if e == nil {
		e = json.Unmarshal(data, &m)
	}
	return m, e
}
func (r *Runner) Formats(ctx context.Context, c Context, link string) ([]Format, error) {
	m, e := r.metadata(ctx, c, link)
	return m.Formats, e
}

func (r *Runner) FormatTable(ctx context.Context, c Context, link string) (string, error) {
	if !validURL(link) {
		return "", errors.New("invalid media URL")
	}
	args, err := c.options()
	if err != nil {
		return "", err
	}
	args = slices.DeleteFunc(args, func(arg string) bool { return arg == "--no-playlist" })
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
		return nil, errors.New("invalid file name")
	}
	root, e := openFolder(folder)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	st, e := root.Lstat(name)
	if e != nil || !st.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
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
func (r *Runner) Probe(ctx context.Context, c Context, name string) (json.RawMessage, error) {
	f, e := openInput(c.Folder, name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := r.run(ctx, "ffprobe", "", append(inputArgs(), "-show_entries", "stream=codec_name,codec_type,width,height,channels:format=duration,size,format_name", "-of", "json"), f)
	if e == nil && !json.Valid(b) {
		return nil, errors.New("invalid probe output")
	}
	return b, e
}
