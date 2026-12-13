package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

type PlaylistChoice string

const (
	PlaylistCancel PlaylistChoice = "cancel"
	PlaylistFirst  PlaylistChoice = "first"
	PlaylistAll    PlaylistChoice = "all"
)

type PlaylistPrompt struct {
	Action     string
	Title      string
	Count      int
	KnownTotal bool
}

type PlaylistConfirmFunc func(PlaylistPrompt) (PlaylistChoice, error)

var ErrPlaylistCancelled = errors.New("playlist action cancelled by user")

const playlistInspectionLimit = 100

// isYouTubePlaylistPreflightURL reports whether rawURL points to a YouTube playlist
// or channel feed without naming a single video. Links with both a video ID and
// list= rely on --no-playlist to default to that single video.
func isYouTubePlaylistPreflightURL(rawURL string) bool {
	if !isYouTubeURL(rawURL) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	path := strings.TrimRight(strings.ToLower(u.Path), "/")
	q := u.Query()
	if host == "youtu.be" {
		return (path == "" || path == "/") && q.Get("list") != ""
	}
	switch path {
	case "/playlist":
		return q.Get("list") != ""
	case "/watch":
		return q.Get("v") == "" && q.Get("list") != ""
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 2 {
		switch parts[len(parts)-1] {
		case "videos", "shorts", "streams", "podcasts", "releases":
			return true
		}
	}
	return false
}

func (r *Runner) inspectPlaylist(ctx context.Context, c Context, link, action string) (PlaylistPrompt, error) {
	a, err := c.options()
	if err != nil {
		return PlaylistPrompt{}, err
	}
	a = append(a, "--flat-playlist", "--skip-download", "--no-warnings",
		"--playlist-end", strconv.Itoa(playlistInspectionLimit+1),
		"--dump-single-json", "--", link)
	data, err := r.run(ctx, "yt-dlp", "", a)
	if err != nil {
		return PlaylistPrompt{}, err
	}
	var flat struct {
		Type          string            `json:"_type"`
		Title         string            `json:"title"`
		PlaylistCount *int              `json:"playlist_count"`
		Entries       []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(data), &flat); err != nil {
		return PlaylistPrompt{}, err
	}
	isPlaylist := flat.Type == "playlist" || len(flat.Entries) > 1 || (flat.PlaylistCount != nil && *flat.PlaylistCount > 1)
	if !isPlaylist {
		return PlaylistPrompt{Action: action, Title: strings.TrimSpace(flat.Title), Count: 1, KnownTotal: true}, nil
	}
	count := len(flat.Entries)
	known := count <= playlistInspectionLimit
	if !known {
		count = playlistInspectionLimit
	}
	if flat.PlaylistCount != nil && *flat.PlaylistCount > 0 {
		count = *flat.PlaylistCount
		known = true
	}
	return PlaylistPrompt{
		Action:     action,
		Title:      strings.TrimSpace(flat.Title),
		Count:      count,
		KnownTotal: known,
	}, nil
}

func confirmPlaylistAction(confirm PlaylistConfirmFunc, prompt PlaylistPrompt) (firstOnly, confirmed bool, err error) {
	if confirm == nil || prompt.Count <= 1 {
		return false, prompt.Count <= 1, nil
	}
	choice, err := confirm(prompt)
	if err != nil {
		return false, false, err
	}
	switch choice {
	case PlaylistAll:
		return false, true, nil
	case PlaylistFirst:
		return true, true, nil
	default:
		return false, false, ErrPlaylistCancelled
	}
}

// PlaylistInfo returns nil for URLs that should use single-video inspection.
func (r *Runner) PlaylistInfo(ctx context.Context, c Context, link, action string) (*PlaylistPrompt, error) {
	if !isYouTubePlaylistPreflightURL(link) {
		return nil, nil
	}
	if err := ValidateURL(link); err != nil {
		return nil, err
	}
	prompt, err := r.inspectPlaylist(ctx, c, link, action)
	if err != nil {
		return nil, err
	}
	return &prompt, nil
}

func (r *Runner) preflightPlaylist(ctx context.Context, c Context, link, action string, confirm PlaylistConfirmFunc) (firstOnly, confirmed bool, err error) {
	if confirm == nil {
		return false, false, nil
	}
	prompt, err := r.PlaylistInfo(ctx, c, link, action)
	if err != nil || prompt == nil {
		return false, false, err
	}
	return confirmPlaylistAction(confirm, *prompt)
}
