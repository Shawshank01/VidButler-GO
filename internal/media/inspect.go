package media

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

type Format struct {
	Code      string `json:"format_id"`
	Extension string `json:"ext"`
	Height    *int   `json:"height"`
	Audio     string `json:"acodec"`
	Video     string `json:"vcodec"`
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
	data, err := r.run(ctx, "yt-dlp", "", append(args, "--playlist-items", "1", "--skip-download", "--list-formats", "--color", "never", "--", link))
	if err != nil {
		return "", err
	}
	// yt-dlp writes extractor messages before the table on stdout.
	output := "\n" + string(data)
	start := strings.Index(output, "\n[info] Available formats for ")
	if start < 0 {
		return "", errors.New("yt-dlp did not return a format table")
	}
	return strings.TrimRight(output[start+1:], "\r\n"), nil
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
	return []string{"-v", "error", "-protocol_whitelist", "fd", "-format_whitelist", "mov,matroska,webm,mp3,wav,flac,ogg,aac,mpegts,avi", "-i", "fd:"}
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
