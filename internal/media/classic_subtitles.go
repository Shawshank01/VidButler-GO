package media

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
)

type ClassicTrack = Track

var originalCaptionLabel = regexp.MustCompile(`(?i)\(original\)`)

var ErrSubtitleUnavailable = errors.New("no subtitles available for the selected language")
var ErrSubtitleNotSaved = errors.New("subtitle file was not saved")

func subtitleUnavailable(output toolOutput) bool {
	const message = "There are no subtitles for the requested languages"
	for _, stream := range [][]byte{output.stdout, output.stderr} {
		for line := range strings.SplitSeq(string(stream), "\n") {
			line = strings.TrimSpace(line)
			line = strings.TrimPrefix(line, "[info] ")
			line = strings.TrimPrefix(line, "ERROR: ")
			if line == message {
				return true
			}
		}
	}
	return false
}

func classicTracks(m metadata) []ClassicTrack {
	if manual := captionTracks(m.Subtitles, "manual"); len(manual) > 0 {
		return manual
	}
	return originalTracks(m)
}

func captionTracks(raw map[string]json.RawMessage, kind string) []ClassicTrack {
	var rows []ClassicTrack
	for code, data := range raw {
		var formats []struct{ Name string }
		if !language.MatchString(code) || code == "live_chat" || json.Unmarshal(data, &formats) != nil || len(formats) == 0 {
			continue
		}
		name := formats[0].Name
		if kind != "manual" {
			name = strings.TrimSpace(originalCaptionLabel.ReplaceAllString(name, ""))
		}
		if name == "" {
			name = strings.ToUpper(strings.TrimSuffix(code, "-orig"))
		}
		rows = append(rows, Track{Code: code, Name: name, Type: kind})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Code < rows[j].Code })
	return rows
}

func originalTracks(m metadata) []Track {
	m.Language = strings.TrimSpace(m.Language)
	var original, related, exact []Track
	primary, _, _ := strings.Cut(strings.ToLower(m.Language), "-")
	for _, t := range captionTracks(m.Automatic, "auto-original") {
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
func isYouTubeURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "youtu.be" ||
		host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") ||
		host == "youtube-nocookie.com" || strings.HasSuffix(host, ".youtube-nocookie.com") ||
		host == "youtubekids.com" || strings.HasSuffix(host, ".youtubekids.com")
}

func youtubeSubtitleArgs(link string) []string {
	if !isYouTubeURL(link) {
		return nil
	}
	// Logged-in YouTube sessions use tv_downgraded+web, where tv_downgraded omits
	// manual tracks and web discards them without a PO token. Including web_embedded
	// recovers manual tracks while keeping cookies intact.
	return []string{"--extractor-args", "youtube:player_client=default,web_embedded"}
}

func (r *Runner) subtitleMetadata(ctx context.Context, c Context, link string) (metadata, Context, error) {
	m, err := r.metadataWithArgs(ctx, c, link, youtubeSubtitleArgs(link)...)
	if err != nil || len(captionTracks(m.Subtitles, "manual")) > 0 || !isYouTubeURL(link) || c.Browser == "" {
		return m, c, err
	}
	// Embedding-disabled or PO-token-gated logged-in sessions still expose manual
	// tracks through unauthenticated clients such as visionos.
	noCookies := c
	noCookies.Browser = ""
	fallback, fallbackErr := r.metadataWithArgs(ctx, noCookies, link, youtubeSubtitleArgs(link)...)
	if ctx.Err() != nil {
		return metadata{}, c, ctx.Err()
	}
	if fallbackErr == nil && len(captionTracks(fallback.Subtitles, "manual")) > 0 {
		return fallback, noCookies, nil
	}
	return m, c, nil
}

func (r *Runner) ClassicTracks(ctx context.Context, c Context, link string) ([]ClassicTrack, error) {
	m, _, e := r.subtitleMetadata(ctx, c, link)
	return classicTracks(m), e
}
func (o DownloadOptions) subtitleArgs(c Context, kind string) ([]string, error) {
	if err := ValidateLang(o.Lang); err != nil {
		return nil, err
	}
	flag := "--write-subs"
	switch kind {
	case "manual":
	case "auto-original":
		flag = "--write-auto-subs"
	default:
		return nil, errors.New("invalid subtitle type")
	}
	a, err := o.sourceArgs(c)
	if err != nil {
		return nil, err
	}
	a = append(a, youtubeSubtitleArgs(o.URL)...)
	return append(a, flag, "--sub-langs", "^"+o.Lang+"$", "--convert-subs", "vtt"), nil
}

func shouldRetrySubtitleWithoutCookies(c Context, link string, err error) bool {
	return isYouTubeURL(link) && c.Browser != "" &&
		(errors.Is(err, ErrSubtitleUnavailable) || errors.Is(err, ErrSubtitleNotSaved))
}

func (r *Runner) saveSubtitleWithFallback(ctx context.Context, c Context, o DownloadOptions, kind string, allowRefresh bool, reused *[]string) ([]string, error) {
	save := func(opts Context) ([]string, error) {
		args, err := o.subtitleArgs(opts, kind)
		if err != nil {
			return nil, err
		}
		return r.saveSubtitle(ctx, opts, o.Lang, append(args, "--skip-download", "--", o.URL), allowRefresh, reused)
	}
	files, err := save(c)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !shouldRetrySubtitleWithoutCookies(c, o.URL, err) {
		return files, err
	}
	c.Browser = ""
	fallback, fallbackErr := save(c)
	if fallbackErr == nil {
		return fallback, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, err
}

func (r *Runner) ClassicSubtitle(ctx context.Context, c Context, link, lang, kind string) ([]string, error) {
	return r.saveSubtitleWithFallback(ctx, c, DownloadOptions{URL: link, Lang: lang}, kind, true, nil)
}

func (r *Runner) saveSubtitle(ctx context.Context, c Context, lang string, args []string, allowRefresh bool, reused *[]string) ([]string, error) {
	suffix := "." + strings.ToLower(lang) + ".vtt"
	isSubtitle := func(name string) bool { return strings.HasSuffix(strings.ToLower(name), suffix) }
	var refresh func(string) bool
	if allowRefresh {
		refresh = isSubtitle
	}
	return r.stageDownload(ctx, c, func(dir string) error {
		output, runErr := r.runTool(ctx, "yt-dlp", dir, args)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return errors.Join(runErr, err)
		}
		hasSubtitle, unexpectedOutput := false, false
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !isSubtitle(entry.Name()) {
				unexpectedOutput = true
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return errors.Join(runErr, err)
			}
			if info.Size() > 0 {
				hasSubtitle = true
			} else {
				unexpectedOutput = true
			}
		}
		if !hasSubtitle && subtitleUnavailable(output) {
			return ErrSubtitleUnavailable
		}
		if runErr != nil {
			return runErr
		}
		if !hasSubtitle {
			return ErrSubtitleNotSaved
		}
		if unexpectedOutput {
			return errors.New("unexpected subtitle download output")
		}
		return nil
	}, nil, refresh, reused)
}
