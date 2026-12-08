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
	"unicode/utf8"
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

type CaptionTranscript struct {
	Text []rune
	cues []captionCue
}

type CaptionPage struct {
	From, Through string
	Text          string
	cue, offset   int
}

type captionCue struct {
	end            int
	start, through string
}

// Times reports the bounds of the cues included in a slice of Text.
func (t CaptionTranscript) Times(start, end int) (string, string) {
	if start < 0 || start >= end || end > len(t.Text) {
		return "", ""
	}
	first := sort.Search(len(t.cues), func(i int) bool { return t.cues[i].end > start })
	last := sort.Search(len(t.cues), func(i int) bool { return t.cues[i].end >= end })
	if last == len(t.cues) {
		return "", ""
	}
	return t.cues[first].start, t.cues[last].through
}

// Pages keeps complete cues together. A cue longer than the limit is split
// at rune boundaries, with its timestamp repeated on each part.
func (t CaptionTranscript) Pages(limit int) []CaptionPage {
	return t.PagesFrom(CaptionPage{}, limit)
}

// PagesFrom rebatches from the exact position of a previously selected page.
func (t CaptionTranscript) PagesFrom(first CaptionPage, limit int) []CaptionPage {
	var pages []CaptionPage
	var current CaptionPage
	var text strings.Builder
	size := 0
	flush := func() {
		if size > 0 {
			current.Text = text.String()
			pages = append(pages, current)
			text.Reset()
			size = 0
		}
	}
	add := func(line string, length, cueIndex, offset int) {
		if size+length > limit {
			flush()
		}
		if size == 0 {
			current.From = t.cues[cueIndex].start
			current.cue, current.offset = cueIndex, offset
		}
		current.Through = t.cues[cueIndex].through
		text.WriteString(line)
		size += length
	}
	for i := first.cue; i < len(t.cues); i++ {
		cue := t.cues[i]
		start := 0
		if i > 0 {
			start = t.cues[i-1].end
		}
		prefix := "[" + cue.start + "] "
		room := limit - len(prefix) - 1
		if room < 1 {
			return nil
		}
		body := t.Text[start+len(prefix) : cue.end-1]
		offset := 0
		if i == first.cue {
			offset = first.offset
		}
		for offset < len(body) {
			n := min(room, len(body)-offset)
			add(prefix+string(body[offset:offset+n])+"\n", len(prefix)+n+1, i, offset)
			offset += n
		}
	}
	flush()
	return pages
}

func parseCaptionTranscript(data string) CaptionTranscript {
	data = strings.ReplaceAll(strings.TrimPrefix(data, "\ufeff"), "\r\n", "\n")
	if !strings.HasPrefix(data, "WEBVTT") {
		return CaptionTranscript{}
	}
	var out strings.Builder
	var cues []captionCue
	offset := 0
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
			text := strings.Join(words, " ")
			out.WriteByte('[')
			out.WriteString(m[1])
			out.WriteString("] ")
			out.WriteString(text)
			out.WriteByte('\n')
			offset += len(m[1]) + 4 + utf8.RuneCountInString(text)
			cues = append(cues, captionCue{end: offset, start: m[1], through: m[2]})
		}
	}
	return CaptionTranscript{Text: []rune(out.String()), cues: cues}
}
func captionText(data string) string {
	return string(parseCaptionTranscript(data).Text)
}

func (r *Runner) Transcript(ctx context.Context, c Context, link, lang string) (string, error) {
	result, err := r.TimedTranscript(ctx, c, link, lang)
	return string(result.Text), err
}

func (r *Runner) TimedTranscript(ctx context.Context, c Context, link, lang string) (CaptionTranscript, error) {
	dir, e := os.MkdirTemp("", "vidbutler-transcript-")
	if e != nil {
		return CaptionTranscript{}, e
	}
	defer os.RemoveAll(dir)
	name, e := r.caption(ctx, c, link, lang, dir)
	if e != nil {
		return CaptionTranscript{}, e
	}
	f, e := os.Open(filepath.Join(dir, name))
	if e != nil {
		return CaptionTranscript{}, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if e != nil || len(b) > 4<<20 {
		return CaptionTranscript{}, errors.New("caption file too large or unreadable")
	}
	transcript := parseCaptionTranscript(string(b))
	if len(transcript.Text) == 0 {
		return CaptionTranscript{}, errors.New("empty transcript")
	}
	return transcript, nil
}
