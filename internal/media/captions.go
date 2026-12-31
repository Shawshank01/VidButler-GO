package media

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Track struct {
	Code string `json:"code"`
	Name string `json:"name,omitempty"`
	Type string `json:"type"`
}

type SubtitleListing struct {
	OK        bool    `json:"ok"`
	Subtitles []Track `json:"subtitles"`
	Auto      bool    `json:"is_auto_generated"`
}

func (r *Runner) Tracks(ctx context.Context, c Context, link string) ([]Track, error) {
	m, _, e := r.subtitleMetadata(ctx, c, link)
	if e != nil {
		return nil, e
	}
	tracks := classicTracks(m)
	if tracks == nil {
		tracks = []Track{}
	}
	return tracks, nil
}

func findSubtitleTrack(tracks []Track, lang string) (Track, bool) {
	for _, track := range tracks {
		if track.Code == lang {
			return track, true
		}
	}
	var prefix Track
	prefixCount := 0
	for _, track := range tracks {
		if strings.EqualFold(track.Code, lang) {
			return track, true
		}
	}
	for _, track := range tracks {
		base, _, _ := strings.Cut(track.Name, "(")
		if strings.EqualFold(track.Name, lang) || strings.EqualFold(strings.TrimSpace(base), lang) {
			return track, true
		}
		if strings.HasPrefix(strings.ToLower(track.Code), strings.ToLower(lang)+"-") {
			prefix, prefixCount = track, prefixCount+1
		}
	}
	if prefixCount == 1 {
		return prefix, true
	}
	return Track{}, false
}

func unavailableTrack(lang string, tracks []Track) error {
	available := make([]string, 0, len(tracks))
	for _, track := range tracks {
		available = append(available, track.Code+" ("+track.Type+")")
	}
	if len(available) == 0 {
		available = append(available, "none")
	}
	return fmt.Errorf("%w: %w", ErrSubtitleUnavailable, ValidationError(fmt.Sprintf("Subtitle language %q is not available for this video. Available: %s.", lang, strings.Join(available, ", "))))
}

func (r *Runner) resolveSubtitle(ctx context.Context, c Context, link, lang string) (Track, Context, error) {
	lang = strings.TrimSpace(lang)
	if err := ValidateLang(lang); err != nil {
		return Track{}, c, err
	}
	m, subCtx, err := r.subtitleMetadata(ctx, c, link)
	if err != nil {
		return Track{}, c, err
	}
	tracks := classicTracks(m)
	if track, found := findSubtitleTrack(tracks, lang); found {
		return track, subCtx, nil
	}
	return Track{}, subCtx, unavailableTrack(lang, tracks)
}

func captionSaved(dir, code string) bool {
	f, err := openInput(dir, "caption."+code+".vtt")
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	return err == nil && info.Size() > 0
}

func (r *Runner) caption(ctx context.Context, c Context, link, lang, dir string) (Track, error) {
	m, subCtx, err := r.subtitleMetadata(ctx, c, link)
	if err != nil {
		return Track{}, err
	}
	return r.fetchCaption(ctx, subCtx, link, lang, dir, m, false)
}

func (r *Runner) fetchCaption(ctx context.Context, subCtx Context, link, lang, dir string, m metadata, translating bool) (Track, error) {
	manual := captionTracks(m.Subtitles, "manual")
	auto := originalTracks(m)
	var track Track
	if lang == "" {
		original := strings.TrimSpace(m.Language)
		if len(auto) > 0 && strings.HasSuffix(auto[0].Code, "-orig") {
			original = strings.TrimSuffix(auto[0].Code, "-orig")
		}
		track, _ = findSubtitleTrack(manual, original)
		if translating && track.Code == "" && len(auto) > 0 {
			track = auto[0]
		}
		if translating && track.Code == "" && len(manual) > 1 {
			return Track{}, ValidationError("Multiple caption languages are available. Ask the user which source language to translate.")
		}
		if track.Code == "" && len(manual) > 0 {
			track = manual[0]
		}
		if track.Code == "" && len(auto) > 0 {
			track = auto[0]
		}
	} else {
		var found bool
		track, found = findSubtitleTrack(manual, lang)
		if !found {
			track, _ = findSubtitleTrack(auto, lang)
		}
	}
	if track.Code == "" {
		if len(manual)+len(auto) == 0 {
			return Track{}, ValidationError("No subtitles or original-language automatic captions are available for this video.")
		}
		return Track{}, unavailableTrack(lang, append(manual, auto...))
	}
	runCaption := func(ctxOpts Context) error {
		args, argErr := (DownloadOptions{URL: link, Lang: track.Code}).subtitleArgs(ctxOpts, track.Type)
		if argErr != nil {
			return argErr
		}
		_, runErr := r.run(ctx, "yt-dlp", dir, append(args, "--skip-download", "--sub-format", "vtt/best", "-o", "caption.%(ext)s", "--", link))
		return runErr
	}
	err := runCaption(subCtx)
	if (err != nil || !captionSaved(dir, track.Code)) && ctx.Err() == nil && isYouTubeURL(link) && subCtx.Browser != "" {
		noCookies := subCtx
		noCookies.Browser = ""
		if fallbackErr := runCaption(noCookies); fallbackErr == nil && captionSaved(dir, track.Code) {
			return track, nil
		}
		if ctx.Err() != nil {
			return Track{}, ctx.Err()
		}
	}
	return track, err
}

var timing = regexp.MustCompile(`^((?:\d{2,9}:)?[0-5]\d:[0-5]\d\.\d{3})[ \t]+-->[ \t]+((?:\d{2,9}:)?[0-5]\d:[0-5]\d\.\d{3})(?:[ \t]|$)`)
var markup = regexp.MustCompile(`<[^<>\n]*>`)

var captionBreak = regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)*`)
var captionHeader = regexp.MustCompile(`^WEBVTT(?:[ \t\n]|$)`)
var captionMetadata = regexp.MustCompile(`^(?:NOTE|STYLE|REGION)(?:[ \t\n]|$)`)
var captionEntities = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", "\"",
	"&apos;", "'", "&nbsp;", " ", "&lrm;", "\u200e", "&rlm;", "\u200f")

type CaptionTranscript struct {
	Track Track
	Text  []rune
	cues  []captionCue
}

type CaptionPage struct {
	From, Through string
	Text          string
	cue, offset   int
}

type captionCue struct {
	textEnd        int
	text           string
	start, through string
	endSeconds     float64
}

func (c captionCue) prefix() string {
	return "[" + c.start + "–" + c.through + "] "
}

// Times reports the bounds of the cues included in a slice of Text.
func (t CaptionTranscript) Times(start, end int) (string, string) {
	if start < 0 || start >= end || end > len(t.Text) {
		return "", ""
	}
	first := sort.Search(len(t.cues), func(i int) bool { return t.cues[i].textEnd > start })
	last := sort.Search(len(t.cues), func(i int) bool { return t.cues[i].textEnd >= end })
	if last == len(t.cues) {
		return "", ""
	}
	latest := t.cues[first]
	for _, cue := range t.cues[first+1 : last+1] {
		if cue.endSeconds > latest.endSeconds {
			latest = cue
		}
	}
	return t.cues[first].start, latest.through
}

// Pages keeps complete cues together. A cue longer than the limit is split
// at rune boundaries, with its time range repeated on each part.
func (t CaptionTranscript) Pages(limit int) []CaptionPage {
	return t.PagesFrom(CaptionPage{}, limit)
}

// PagesFrom rebatches from the exact position of a previously selected page.
func (t CaptionTranscript) PagesFrom(first CaptionPage, limit int) []CaptionPage {
	var pages []CaptionPage
	var current CaptionPage
	var text strings.Builder
	var latestEnd float64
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
		cue := t.cues[cueIndex]
		if size == 0 {
			current.From = cue.start
			current.cue, current.offset = cueIndex, offset
		}
		if size == 0 || cue.endSeconds > latestEnd {
			current.Through = cue.through
			latestEnd = cue.endSeconds
		}
		text.WriteString(line)
		size += length
	}
	for i := first.cue; i < len(t.cues); i++ {
		cue := t.cues[i]
		start := 0
		if i > 0 {
			start = t.cues[i-1].textEnd
		}
		prefix := cue.prefix()
		prefixSize := utf8.RuneCountInString(prefix)
		room := limit - prefixSize - 1
		if room < 1 {
			return nil
		}
		body := t.Text[start+prefixSize : cue.textEnd-1]
		offset := 0
		if i == first.cue {
			offset = first.offset
		}
		for offset < len(body) {
			n := min(room, len(body)-offset)
			add(prefix+string(body[offset:offset+n])+"\n", prefixSize+n+1, i, offset)
			offset += n
		}
	}
	flush()
	return pages
}

func captionSeconds(value string) float64 {
	var seconds float64
	for component := range strings.SplitSeq(value, ":") {
		number, _ := strconv.ParseFloat(component, 64)
		seconds = seconds*60 + number
	}
	return seconds
}

// LaterCaptionTime returns the later of two WebVTT timestamps.
func LaterCaptionTime(a, b string) string {
	if a == "" || captionSeconds(b) > captionSeconds(a) {
		return b
	}
	return a
}

func parseCaptionTranscript(data string, rolling bool) CaptionTranscript {
	data = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimPrefix(data, "\ufeff"))
	if !captionHeader.MatchString(data) {
		return CaptionTranscript{}
	}
	var out strings.Builder
	var cues []captionCue
	var previousText, previousLine string
	var previousEnd float64
	offset := 0
	for _, block := range captionBreak.Split(data, -1)[1:] {
		if captionMetadata.MatchString(block) {
			continue
		}
		lines := strings.Split(block, "\n")
		if !strings.Contains(lines[0], "-->") {
			lines = lines[1:]
		}
		if len(lines) < 2 {
			continue
		}
		times := timing.FindStringSubmatch(lines[0])
		if times == nil {
			continue
		}
		start, end := captionSeconds(times[1]), captionSeconds(times[2])
		if end <= start {
			continue
		}
		var words []string
		for _, line := range lines[1:] {
			line = captionEntities.Replace(markup.ReplaceAllString(line, ""))
			line = strings.Join(strings.Fields(line), " ")
			line = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return -1
				}
				return r
			}, line)
			if line != "" {
				words = append(words, line)
			}
		}
		if len(words) == 0 {
			continue
		}
		fullText := strings.Join(words, " ")
		text := fullText
		if rolling && start <= previousEnd+1 {
			if fullText == previousText {
				text = ""
			} else if words[0] == previousLine {
				text = strings.Join(words[1:], " ")
			}
		}
		previousText, previousLine, previousEnd = fullText, words[len(words)-1], end
		if text != "" {
			cue := captionCue{text: text, start: times[1], through: times[2], endSeconds: end}
			prefix := cue.prefix()
			out.WriteString(prefix)
			out.WriteString(text)
			out.WriteByte('\n')
			offset += utf8.RuneCountInString(prefix) + utf8.RuneCountInString(text) + 1
			cue.textEnd = offset
			cues = append(cues, cue)
		}
	}
	return CaptionTranscript{Text: []rune(out.String()), cues: cues}
}

func (r *Runner) TimedTranscript(ctx context.Context, c Context, link, lang string) (CaptionTranscript, error) {
	lang = strings.TrimSpace(lang)
	if lang != "" {
		if err := ValidateLang(lang); err != nil {
			return CaptionTranscript{}, err
		}
	}
	dir, e := os.MkdirTemp("", "vidbutler-transcript-")
	if e != nil {
		return CaptionTranscript{}, e
	}
	defer os.RemoveAll(dir)
	track, e := r.caption(ctx, c, link, lang, dir)
	if e != nil {
		return CaptionTranscript{}, e
	}
	transcript, _, e := readCaptions(dir, track)
	return transcript, e
}

func readCaptions(dir string, track Track) (CaptionTranscript, []byte, error) {
	f, e := openInput(dir, "caption."+track.Code+".vtt")
	if e != nil {
		return CaptionTranscript{}, nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if e != nil || len(b) > 4<<20 {
		return CaptionTranscript{}, nil, ValidationError("The caption file is too large or unreadable.")
	}
	transcript := parseCaptionTranscript(string(b), track.Type == "auto-original")
	if len(transcript.Text) == 0 {
		return CaptionTranscript{}, nil, ValidationError("The caption file did not contain any readable transcript text.")
	}
	transcript.Track = track
	return transcript, b, nil
}
