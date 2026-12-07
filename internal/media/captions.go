package media

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Track struct {
	Code string `json:"code"`
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
}

func (r *Runner) Tracks(ctx context.Context, c Context, link string) ([]Track, error) {
	m, e := r.metadata(ctx, c, link)
	if e != nil {
		return nil, e
	}
	var tracks []Track
	for code, data := range m.Subtitles {
		if language.MatchString(code) && code != "live_chat" {
			tracks = append(tracks, Track{code, "manual", captionName(data)})
		}
	}
	sort.Slice(tracks, func(i, j int) bool {
		if tracks[i].Code == m.Language {
			return true
		}
		return tracks[j].Code != m.Language && tracks[i].Code < tracks[j].Code
	})
	var auto []string
	for code := range m.Automatic {
		if language.MatchString(code) && (strings.HasSuffix(code, "-orig") || code == m.Language) {
			auto = append(auto, code)
		}
	}
	sort.Strings(auto)
	for _, code := range auto {
		tracks = append(tracks, Track{code, "auto-original", strings.TrimSpace(originalCaptionLabel.ReplaceAllString(captionName(m.Automatic[code]), ""))})
	}
	return tracks, nil
}

func captionName(data json.RawMessage) string {
	var rows []struct{ Name string }
	if json.Unmarshal(data, &rows) == nil && len(rows) > 0 {
		return rows[0].Name
	}
	return ""
}
func (r *Runner) caption(ctx context.Context, c Context, link, lang, dir string) (string, error) {
	if lang != "" && !language.MatchString(lang) {
		return "", errors.New("invalid language")
	}
	tracks, e := r.Tracks(ctx, c, link)
	if e != nil {
		return "", e
	}
	for _, t := range tracks {
		if lang != "" && t.Code != lang && strings.TrimSuffix(t.Code, "-orig") != lang {
			continue
		}
		flag := "--write-subs"
		if t.Type != "manual" {
			flag = "--write-auto-subs"
		}
		a, e := c.options()
		if e != nil {
			return "", e
		}
		_, e = r.run(ctx, "yt-dlp", dir, append(a, "--playlist-items", "1", "--skip-download", flag, "--sub-langs", "^"+t.Code+"$", "--sub-format", "vtt/best", "--convert-subs", "vtt", "-o", "caption.%(ext)s", "--", link))
		if e != nil {
			return "", e
		}
		return "caption." + t.Code + ".vtt", nil
	}
	return "", errors.New("no matching captions")
}

var timing = regexp.MustCompile(`^((?:\d{2,9}:)?[0-5]\d:[0-5]\d\.\d{3})[ \t]+-->[ \t]+((?:\d{2,9}:)?[0-5]\d:[0-5]\d\.\d{3})`)
var markup = regexp.MustCompile(`<[^<>\n]*>`)

func captionText(data string) string {
	data = strings.ReplaceAll(strings.TrimPrefix(data, "\ufeff"), "\r\n", "\n")
	if !strings.HasPrefix(data, "WEBVTT") {
		return ""
	}
	var out strings.Builder
	last := ""
	for _, block := range strings.Split(data, "\n\n") {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		if len(lines) < 2 || strings.HasPrefix(lines[0], "NOTE") {
			continue
		}
		if !timing.MatchString(lines[0]) {
			lines = lines[1:]
		}
		m := timing.FindStringSubmatch(lines[0])
		if m == nil {
			continue
		}
		var words []string
		for _, line := range lines[1:] {
			text := strings.Join(strings.Fields(html.UnescapeString(markup.ReplaceAllString(line, ""))), " ")
			if text != "" && text != last {
				words = append(words, text)
			}
			last = text
		}
		if len(words) > 0 {
			out.WriteByte('[')
			out.WriteString(m[1])
			out.WriteString("] ")
			out.WriteString(strings.Join(words, " "))
			out.WriteByte('\n')
		}
	}
	return out.String()
}
func (r *Runner) Transcript(ctx context.Context, c Context, link, lang string) (string, error) {
	dir, e := os.MkdirTemp("", "vidbutler-transcript-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(dir)
	name, e := r.caption(ctx, c, link, lang, dir)
	if e != nil {
		return "", e
	}
	f, e := os.Open(filepath.Join(dir, name))
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if e != nil || len(b) > 4<<20 {
		return "", errors.New("caption file too large or unreadable")
	}
	text := captionText(string(b))
	if text == "" {
		return "", errors.New("empty transcript")
	}
	return text, nil
}
