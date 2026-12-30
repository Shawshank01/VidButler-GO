package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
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
	links    [3]string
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

// ConfirmedPlaylist records the user's final choice. Keep entry URLs and IDs local to
// recognize retries for both selected and deselected videos.
type ConfirmedPlaylist struct {
	Items   []int `json:"items,omitempty"`
	All     bool  `json:"all,omitempty"`
	source  string
	entries []PlaylistEntry
}

// Match distinguishes the playlist itself (index zero) from a known preview entry.
func (p *ConfirmedPlaylist) Match(link string) (index int, known bool) {
	link = strings.TrimSpace(link)
	if link == "" {
		return 0, false
	}
	// A mixed watch URL can refer to an excluded video even when it is the source.
	if link == p.source && (!isYouTubeURL(link) || isYouTubePlaylistPreflightURL(link)) {
		return 0, true
	}
	for _, entry := range p.entries {
		if slices.Contains(entry.links[:], link) {
			return entry.Index, true
		}
	}
	if !isYouTubeURL(p.source) || !isYouTubeURL(link) {
		return 0, false
	}
	source, _ := url.Parse(p.source)
	u, _ := url.Parse(link)
	id := u.Query().Get("v")
	path := strings.Trim(u.Path, "/")
	if strings.EqualFold(u.Hostname(), "youtu.be") {
		id = path
	} else if kind, value, ok := strings.Cut(path, "/"); ok && (kind == "shorts" || kind == "live" || kind == "embed") {
		id = value
	}
	if id != "" {
		for _, entry := range p.entries {
			if id == entry.videoID {
				return entry.Index, true
			}
		}
		return 0, false
	}
	list := source.Query().Get("list")
	return 0, link == p.source || list != "" && list == u.Query().Get("list")
}

func (p *ConfirmedPlaylist) Covers(link string) bool {
	_, known := p.Match(link)
	return known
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
	if len(parts) == 1 && strings.HasPrefix(parts[0], "@") && len(parts[0]) > 1 {
		return true
	}
	if len(parts) == 2 && parts[1] != "" {
		switch parts[0] {
		case "channel", "user", "c":
			return true
		case "shorts", "live", "embed", "v":
			return false
		}
	}
	if len(parts) >= 2 {
		switch parts[len(parts)-1] {
		case "videos", "shorts", "streams", "podcasts", "releases", "playlists":
			return true
		}
	}
	return false
}

// InspectSource uses yt-dlp's result to distinguish collections from individual
// videos on sites where the URL alone cannot tell us which to expect.
func (r *Runner) InspectSource(ctx context.Context, c Context, link, action string) (*PlaylistPrompt, Info, error) {
	link = strings.TrimSpace(link)
	if err := ValidateURL(link); err != nil {
		return nil, Info{}, err
	}
	if isYouTubeURL(link) && !isYouTubePlaylistPreflightURL(link) {
		if action == "info" {
			video, err := r.Info(ctx, c, link)
			return nil, video, err
		}
		return nil, Info{}, nil
	}
	a, err := c.options()
	if err != nil {
		return nil, Info{}, err
	}
	a = append(a, "--flat-playlist", "--skip-download", "--no-warnings",
		"--playlist-end", strconv.Itoa(PlaylistInspectionLimit+1),
		"--dump-single-json", "--", link)
	data, err := r.run(ctx, "yt-dlp", "", a)
	if err != nil {
		return nil, Info{}, err
	}
	var flat struct {
		Type string `json:"_type"`
		metadata
		PlaylistCount *int `json:"playlist_count"`
		Entries       []struct {
			Type        string            `json:"_type"`
			Entries     []json.RawMessage `json:"entries"`
			ID          string            `json:"id"`
			URL         string            `json:"url"`
			WebpageURL  string            `json:"webpage_url"`
			OriginalURL string            `json:"original_url"`
			Index       int               `json:"playlist_index"`
			Title       string            `json:"title"`
			Duration    float64           `json:"duration"`
			LiveStatus  string            `json:"live_status"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(data), &flat); err != nil {
		return nil, Info{}, err
	}
	if flat.Type != "playlist" && flat.Type != "multi_video" && flat.Entries == nil {
		flat.OK = true
		return nil, flat.videoInfo(), nil
	}
	// A channel root may yield tabs rather than videos. Never apply a video selection to tabs.
	for _, item := range flat.Entries {
		if item.Type == "playlist" || item.Type == "multi_video" || item.Entries != nil || isYouTubePlaylistPreflightURL(item.URL) || isYouTubePlaylistPreflightURL(item.WebpageURL) {
			return nil, Info{}, ValidationError("This collection contains nested playlists. Open a specific playlist or channel tab (Videos, Shorts, or Streams) instead.")
		}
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
		entry := PlaylistEntry{
			videoID:  item.ID,
			links:    [3]string{item.URL, item.WebpageURL, item.OriginalURL},
			Index:    index,
			Title:    strings.TrimSpace(item.Title),
			Upcoming: item.LiveStatus == "is_upcoming",
		}
		if item.Duration > 0 {
			entry.Duration = displayDuration(item.Duration)
		}
		entries = append(entries, entry)
	}
	return &PlaylistPrompt{
		Entries:    entries,
		Action:     action,
		Title:      strings.TrimSpace(flat.Title),
		Count:      count,
		KnownTotal: known,
	}, Info{}, nil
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

func (r *Runner) preflightPlaylist(ctx context.Context, c Context, link, action string, confirm PlaylistConfirmFunc) ([]int, bool, error) {
	if confirm == nil {
		return nil, false, nil
	}
	prompt, _, err := r.InspectSource(ctx, c, link, action)
	if err != nil || prompt == nil {
		return nil, false, err
	}
	return confirmPlaylistAction(confirm, *prompt)
}
