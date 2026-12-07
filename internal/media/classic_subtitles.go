package media

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

type ClassicTrack struct{ Code, Name, Type string }

func classicTracks(m metadata) []ClassicTrack {
	rows := func(raw map[string]json.RawMessage, kind string) []ClassicTrack {
		var rows []ClassicTrack
		for code, data := range raw {
			var formats []struct{ Name string }
			if !language.MatchString(code) || code == "live_chat" || json.Unmarshal(data, &formats) != nil || len(formats) == 0 {
				continue
			}
			name := formats[0].Name
			if kind != "manual" {
				name = strings.TrimSpace(strings.ReplaceAll(name, "(Original)", ""))
			}
			if name == "" {
				name = strings.ToUpper(strings.TrimSuffix(code, "-orig"))
			}
			rows = append(rows, ClassicTrack{code, name, kind})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].Code < rows[j].Code })
		return rows
	}
	if manual := rows(m.Subtitles, "manual"); len(manual) > 0 {
		return manual
	}
	var original, related, exact []ClassicTrack
	primary, _, _ := strings.Cut(strings.ToLower(m.Language), "-")
	for _, t := range rows(m.Automatic, "auto-original") {
		code := strings.ToLower(t.Code)
		if code == strings.ToLower(m.Language)+"-orig" {
			return []ClassicTrack{t}
		}
		if strings.HasSuffix(code, "-orig") {
			original = append(original, t)
			if strings.SplitN(code, "-", 2)[0] == primary {
				related = append(related, t)
			}
		}
		if strings.EqualFold(t.Code, m.Language) {
			exact = []ClassicTrack{t}
		}
	}
	if len(related) == 1 {
		return related
	}
	if len(original) == 1 {
		return original
	}
	return exact
}
func (r *Runner) ClassicTracks(ctx context.Context, c Context, link string) ([]ClassicTrack, error) {
	m, e := r.metadata(ctx, c, link)
	return classicTracks(m), e
}
func subtitleArgs(c Context, link, lang, kind string) ([]string, error) {
	if !validURL(link) || !language.MatchString(lang) {
		return nil, errors.New("invalid subtitle or URL")
	}
	flag := "--write-subs"
	switch kind {
	case "manual":
	case "auto-original":
		flag = "--write-auto-subs"
	default:
		return nil, errors.New("invalid subtitle type")
	}
	a, e := c.options()
	if e != nil {
		return nil, e
	}
	return append(a, "--playlist-items", "1", flag, "--sub-langs", "^"+lang+"$", "--convert-subs", "vtt"), nil
}
func (r *Runner) ClassicSubtitle(ctx context.Context, c Context, link, lang, kind string) ([]string, error) {
	a, e := subtitleArgs(c, link, lang, kind)
	if e != nil {
		return nil, e
	}
	return r.classicSidecars(ctx, c, link, a, func(name string) bool { return strings.HasSuffix(name, "."+lang+".vtt") })
}
func (r *Runner) classicSidecars(ctx context.Context, c Context, link string, a []string, refresh func(string) bool) ([]string, error) {
	return r.stageOutputs(ctx, c, func(dir string) error {
		_, e := r.run(ctx, "yt-dlp", dir, append(a, "--skip-download", "--", link))
		return e
	}, nil, refresh)
}
