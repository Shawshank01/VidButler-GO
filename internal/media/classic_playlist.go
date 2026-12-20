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

type PlaylistEntry struct {
	videoID  string
	Index    int    `json:"index"`
	Title    string `json:"title"`
	Duration string `json:"duration,omitempty"`
	Upcoming bool   `json:"upcoming,omitempty"`
}

type PlaylistPrompt struct {
	Entries    []PlaylistEntry
	Selected   []int
	Action     string
	Title      string
	Count      int
	KnownTotal bool
}

// ConfirmedPlaylist records the user's final choice. Keep source IDs local to
// recognize retries for both selected and deselected videos.
type ConfirmedPlaylist struct {
	Items   []int `json:"items,omitempty"`
	All     bool  `json:"all,omitempty"`
	source  string
	entries []PlaylistEntry
}

func (p *ConfirmedPlaylist) Covers(link string) bool {
	if link == p.source {
		return true
	}
	if !isYouTubeURL(link) {
		return false
	}
	source, _ := url.Parse(p.source)
	u, _ := url.Parse(strings.TrimSpace(link))
	if list := source.Query().Get("list"); list != "" && list == u.Query().Get("list") {
		return true
	}
	id := u.Query().Get("v")
	path := strings.Trim(u.Path, "/")
	if strings.EqualFold(u.Hostname(), "youtu.be") {
		id = path
	} else if kind, value, ok := strings.Cut(path, "/"); ok && (kind == "shorts" || kind == "live" || kind == "embed") {
		id = value
	}
	for _, entry := range p.entries {
		if id != "" && id == entry.videoID {
			return true
		}
	}
	return false
}

type PlaylistConfirmFunc func(PlaylistPrompt) (PlaylistChoice, error)

var ErrPlaylistCancelled = errors.New("playlist action cancelled by user")

const PlaylistInspectionLimit = 100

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
		"--playlist-end", strconv.Itoa(PlaylistInspectionLimit+1),
		"--dump-single-json", "--", link)
	data, err := r.run(ctx, "yt-dlp", "", a)
	if err != nil {
		return PlaylistPrompt{}, err
	}
	var flat struct {
		Type          string `json:"_type"`
		Title         string `json:"title"`
		PlaylistCount *int   `json:"playlist_count"`
		Entries       []struct {
			ID         string  `json:"id"`
			Index      int     `json:"playlist_index"`
			Title      string  `json:"title"`
			Duration   float64 `json:"duration"`
			LiveStatus string  `json:"live_status"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(data), &flat); err != nil {
		return PlaylistPrompt{}, err
	}
	isPlaylist := flat.Type == "playlist" || len(flat.Entries) > 1 || (flat.PlaylistCount != nil && *flat.PlaylistCount > 1)
	if !isPlaylist {
		return PlaylistPrompt{Action: action, Title: strings.TrimSpace(flat.Title), Count: 1, KnownTotal: true}, nil
	}
	count := len(flat.Entries)
	known := count <= PlaylistInspectionLimit
	if !known {
		count = PlaylistInspectionLimit
	}
	if flat.PlaylistCount != nil && *flat.PlaylistCount >= len(flat.Entries) && *flat.PlaylistCount > 0 {
		count = *flat.PlaylistCount
		known = true
	}
	var entries []PlaylistEntry
	for i, item := range flat.Entries[:min(len(flat.Entries), PlaylistInspectionLimit)] {
		index := item.Index
		if index <= 0 {
			index = i + 1
		}
		entry := PlaylistEntry{videoID: item.ID, Index: index, Title: strings.TrimSpace(item.Title), Upcoming: item.LiveStatus == "is_upcoming"}
		if item.Duration > 0 {
			entry.Duration = displayDuration(item.Duration)
		}
		entries = append(entries, entry)
	}
	return PlaylistPrompt{
		Entries:    entries,
		Action:     action,
		Title:      strings.TrimSpace(flat.Title),
		Count:      count,
		KnownTotal: known,
	}, nil
}

// A nil selection means all entries. Never treat an empty or malformed reply as all.
func (p PlaylistPrompt) validateSelection(items []int) ([]int, error) {
	invalid := ValidationError("Select one or more distinct videos from the playlist preview.")
	if len(items) == 0 || len(items) > len(p.Entries) {
		return nil, invalid
	}
	wanted := make(map[int]bool, len(items))
	for _, i := range items {
		if i < 1 || wanted[i] {
			return nil, invalid
		}
		wanted[i] = true
	}
	var ordered []int
	for _, entry := range p.Entries {
		if wanted[entry.Index] {
			ordered = append(ordered, entry.Index)
			delete(wanted, entry.Index)
		}
	}
	if len(wanted) != 0 {
		return nil, invalid
	}
	return ordered, nil
}

func playlistArgs(args []string, items []int) []string {
	if len(items) == 0 {
		return args
	}
	values := make([]string, len(items))
	for i, index := range items {
		values[i] = strconv.Itoa(index)
	}
	return append(args, "--playlist-items", strings.Join(values, ","))
}

func confirmPlaylistAction(confirm PlaylistConfirmFunc, prompt PlaylistPrompt) ([]int, bool, error) {
	if confirm == nil || prompt.Count <= 1 {
		return nil, prompt.Count <= 1, nil
	}
	choice, err := confirm(prompt)
	if err != nil {
		return nil, false, err
	}
	switch choice {
	case PlaylistAll:
		return nil, true, nil
	case PlaylistFirst:
		return []int{1}, true, nil
	}
	var items []int
	if json.Unmarshal([]byte(choice), &items) != nil {
		return nil, false, ErrPlaylistCancelled
	}
	selected, err := prompt.validateSelection(items)
	return selected, err == nil, err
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

func (r *Runner) preflightPlaylist(ctx context.Context, c Context, link, action string, confirm PlaylistConfirmFunc) ([]int, bool, error) {
	if confirm == nil {
		return nil, false, nil
	}
	prompt, err := r.PlaylistInfo(ctx, c, link, action)
	if err != nil || prompt == nil {
		return nil, false, err
	}
	return confirmPlaylistAction(confirm, *prompt)
}
