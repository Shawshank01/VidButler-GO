package ai

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

var webURLs = regexp.MustCompile("(?i)https?://[^\\s<>\"'`]+")
var exactHeight = regexp.MustCompile(`(?i)\b(?:(exact(?:ly)?|up to|at most|no higher than|no more than|max(?:imum)?|under)\s+)?(\d{3,5}\s*[x×]\s*\d{3,4}p?|[0-9]{3,4}p|[248]k|qhd|uhd)\b(\s+or (?:lower|less|below)\b)?`)
var heightValue = regexp.MustCompile(`(?i)^(?:\d{3,5}\s*[x×]\s*)?(\d{3,4})p?$`)
var namedFormat = regexp.MustCompile(`(?i)\bformats?\s+(?:(?:codes?|ids?)\s+)?([0-9a-z_-]+(?:\+[0-9a-z_-]+)?)`)
var pairedFormat = regexp.MustCompile(`(?i)\b(\d{2,4}(?:-[a-z0-9]+)?\+\d{2,4}(?:-[a-z0-9]+)?)\b`)
var acceptance = regexp.MustCompile(`(?i)^(?:yes|yep|sure|ok|proceed|go ahead|do it|please do|yeah)\b`)
var beforeSubtitle = regexp.MustCompile(`(?i)\b(?:add|burn|hardsub|with|in|download)\s+([a-z]{2,3}(?:-[a-z0-9]+)?)\s+(?:hardsubs?|subtitles?|subs?|captions?)\b`)
var afterSubtitle = regexp.MustCompile(`(?i)\b([a-z]{2,3}(?:-[a-z0-9]+)?)\s+(?:hardsubs?|subtitles?|subs?|captions?)\b`)
var asciiLetters = regexp.MustCompile(`[a-zA-Z]`)
var subtitleAtTop = regexp.MustCompile(`(?i)\btop\b`)
var hevcRequest = regexp.MustCompile(`(?i)\b(?:hevc|h\.?265|x265)\b`)
var mp3Request = regexp.MustCompile(`(?i)\b(?:mp3|compatib[a-z]*|can['’]?t play|won['’]?t play|doesn['’]?t play|not playing|device|car stereo|legacy|player)\b`)
var temporaryCleanup = regexp.MustCompile(`(?i)\b(?:delete|remove|clean up|yes)\b.*\b(?:temp|temporary|intermediate)\b`)
var fullCleanup = regexp.MustCompile(`(?i)\b(?:delete|remove|clean up)\s+(?:all|everything)\b`)

func canonicalURL(value string) string {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && !(u.Scheme == "http" && port == "80") && !(u.Scheme == "https" && port == "443") {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u.Host = host
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func foreign(history []Message, value string) bool {
	target := canonicalURL(value)
	if target == "" {
		return false
	}
	for _, m := range history {
		if m.Role == "user" {
			for _, match := range webURLs.FindAllStringIndex(m.Text, -1) {
				u := m.Text[match[0]:match[1]]
				if canonicalURL(u) == target || userURL(m.Text, match) == target ||
					canonicalURL(strings.TrimRight(u, ".,;:!?)]}")) == target {
					return false
				}
			}
		}
	}
	return true
}

func previousURL(history []Message) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role != "user" {
			continue
		}
		found := ""
		for _, match := range webURLs.FindAllStringIndex(history[i].Text, -1) {
			if u := userURL(history[i].Text, match); u != "" {
				if found != "" && found != u {
					return ""
				}
				found = u
			}
		}
		if found != "" {
			return found
		}
	}
	return ""
}

func userURL(text string, match []int) string {
	raw := strings.TrimRight(text[match[0]:match[1]], ".,;:!")
	if match[0] > 0 && text[match[0]-1] == '(' && strings.HasSuffix(raw, ")") &&
		strings.Count(raw, ")") > strings.Count(raw, "(") {
		raw = strings.TrimSuffix(raw, ")")
	}
	return canonicalURL(raw)
}

func previousFile(history []Message, userText string) string {
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Role != "tool" || m.Name == "delete_files" {
			continue
		}
		var result struct {
			Files []json.RawMessage `json:"files"`
			File  string            `json:"file"`
		}
		if json.Unmarshal([]byte(m.Text), &result) != nil {
			if m.Name == "reencode_mp4" || m.Name == "extract_audio_from_file" {
				var file string
				if json.Unmarshal([]byte(m.Text), &file) == nil {
					return file
				}
			}
			_ = json.Unmarshal([]byte(m.Text), &result.Files)
		}
		if result.File != "" {
			return result.File
		}
		if len(result.Files) == 0 {
			continue
		}
		var found string
		for _, item := range result.Files {
			var name string
			if json.Unmarshal(item, &name) != nil {
				var entry struct{ Name string }
				_ = json.Unmarshal(item, &entry)
				name = entry.Name
			}
			if name != "" && (len(result.Files) == 1 || strings.Contains(userText, name)) {
				if found != "" && found != name {
					return ""
				}
				found = name
			}
		}
		return found
	}
	return ""
}

func normalizeArgs(tool Tool, raw json.RawMessage, history []Message) (json.RawMessage, bool) {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil || args == nil {
		return raw, false
	}
	properties, _ := tool.Parameters["properties"].(map[string]any)
	for key, value := range args {
		if str, ok := value.(string); ok {
			str = strings.TrimSpace(str)
			if key == "format" || key == "container" || key == "subtitle_format" {
				str = strings.ToLower(str)
			}
			args[key] = str
		}
	}
	set := func(key string, aliases ...string) {
		if _, ok := properties[key]; !ok {
			return
		}
		for _, alias := range aliases {
			if v := str(args[alias]); v != "" && missingArg(args[key]) {
				args[key] = v
			}
			delete(args, alias)
		}
	}
	set("url", "link", "video_url", "video", "uri", "target_url", "webpage_url")
	// Some providers mark every playlist URL as a whole-playlist request.
	// Keep the narrower selection and let the tool validate every index.
	if tool.Name == "download_video" || tool.Name == "download_audio" {
		if items, ok := args["playlist_items"].([]any); ok && len(items) > 0 && args["playlist"] == true {
			delete(args, "playlist")
		}
	}
	set("file", "filename", "file_name", "filePath", "filepath", "file_path", "name", "video", "video_file", "media", "path", "target")
	if _, ok := properties["lang"]; ok {
		for _, key := range []string{"lang", "language", "subtitle", "subtitles", "subtitle_lang", "sub_lang", "subtitleLang", "subLanguage", "lang_code", "language_code", "code"} {
			if value := languageArgument(args[key]); value != "" && (key == "lang" || missingArg(args["lang"])) {
				args["lang"] = value
			}
			if key != "lang" {
				delete(args, key)
			}
		}
	}
	if _, ok := properties["url"]; ok && missingArg(args["url"]) {
		if u := previousURL(history); u != "" {
			args["url"] = u
		}
	}
	var userText, assistantText string
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			userText = history[i].Text
			for j := i - 1; j >= 0; j-- {
				if history[j].Role == "assistant" && history[j].Text != "" {
					assistantText = history[j].Text
					break
				}
			}
			break
		}
	}
	if _, ok := properties["file"]; ok && missingArg(args["file"]) {
		if file := previousFile(history, userText); file != "" {
			args["file"] = file
		}
	}
	if _, ok := properties["lang"]; ok {
		languageRequest := userText
		if acceptance.MatchString(strings.TrimSpace(userText)) {
			languageRequest += "\n" + assistantText
		}
		if code := knownSubtitle(history, str(args["lang"]), languageRequest); code != "" {
			args["lang"] = code
		}
	}
	request := webURLs.ReplaceAllString(userText, " ")
	video := tool.Name == "download_video" || tool.Name == "download_section" && args["media_type"] == "video"
	if _, ok := properties["height"]; ok {
		if video && missingArg(args["height"]) && missingArg(args["max_height"]) {
			for _, key := range []string{"resolution", "res", "quality", "maxHeight"} {
				if height := parseVideoHeight(fmt.Sprint(args[key])); height != 0 {
					if key == "maxHeight" {
						args["max_height"] = height
					} else {
						args["height"] = height
					}
					break
				}
			}
		}
		for _, key := range []string{"resolution", "res", "quality", "maxHeight"} {
			delete(args, key)
		}
	}
	if video {
		explicitHeight := applyRequestedHeight(args, request)
		if tool.Name == "download_video" && (explicitHeight || missingArg(args["format_code"])) {
			code := requestedFormat(request, !explicitHeight)
			if code == "" && !explicitHeight && acceptance.MatchString(strings.TrimSpace(request)) {
				code = requestedFormat(assistantText, true)
			}
			if code != "" {
				args["format_code"] = code
			}
		}
		if missingArg(args["container"]) {
			if tool.Name == "download_section" || missingArg(args["height"]) && missingArg(args["max_height"]) {
				args["container"] = "mp4"
			}
			for _, container := range []string{"mkv", "webm", "mp4"} {
				if mentions(request, container) || acceptance.MatchString(strings.TrimSpace(request)) && mentions(assistantText, container) {
					args["container"] = container
					break
				}
			}
		}
	}
	if tool.Name == "download_audio" || tool.Name == "extract_audio_from_file" || tool.Name == "download_section" && args["media_type"] == "audio" {
		if missingArg(args["format"]) {
			args["format"] = "best"
			if mp3Request.MatchString(request) {
				args["format"] = "mp3"
			} else {
				for _, format := range []string{"m4a", "opus", "flac", "wav"} {
					if mentions(request, format) {
						args["format"] = format
						break
					}
				}
			}
		}
	}
	if tool.Name == "download_with_hardsub" || tool.Name == "download_with_translated_hardsub" {
		set("position", "subtitle_position", "subtitlePosition", "placement", "align", "alignment")
		set("codec", "video_codec", "videoCodec", "vcodec")
		if position := str(args["position"]); position != "" {
			args["position"] = strings.ToLower(position)
		} else if missingArg(args["position"]) {
			args["position"] = "bottom"
			if subtitleAtTop.MatchString(request) {
				args["position"] = "top"
			}
		}
		if codec := str(args["codec"]); codec != "" {
			switch strings.ToLower(strings.ReplaceAll(codec, ".", "")) {
			case "hevc", "h265", "x265":
				args["codec"] = "hevc"
			case "h264", "avc", "x264":
				args["codec"] = "h264"
			}
		} else if missingArg(args["codec"]) {
			args["codec"] = "h264"
			if hevcRequest.MatchString(request) {
				args["codec"] = "hevc"
			}
		}
	}
	inferredDelete := false
	if tool.Name == "delete_files" {
		set("files", "file", "filename", "name")
		delete(args, "all")
		files := args["files"]
		if name, ok := files.(string); ok {
			if strings.TrimSpace(name) == "" || deletionPlaceholder(name) {
				files = nil
			} else {
				files = []string{name}
			}
		}
		if list, ok := files.([]any); ok && (len(list) == 0 || len(list) == 1 && deletionPlaceholder(list[0])) {
			files = nil
		}
		if files == nil {
			recovered := cleanupFiles(history, userText)
			inferredDelete = len(recovered) > 0
			files = append([]string{}, recovered...)
		}
		if names, ok := files.([]any); ok {
			for i, entry := range names {
				if name, ok := entry.(string); ok {
					names[i] = strings.TrimSpace(name)
				}
			}
		}
		args["files"] = files
	}
	data, err := json.Marshal(args)
	if err != nil {
		return raw, false
	}
	return data, inferredDelete
}

func deletionPlaceholder(value any) bool {
	name, ok := value.(string)
	if !ok {
		return false
	}
	name = strings.TrimSpace(name)
	return name == "*" || strings.EqualFold(name, "all")
}

func missingArg(value any) bool {
	text, isString := value.(string)
	return value == nil || isString && strings.TrimSpace(text) == ""
}

func languageArgument(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		if len(v) > 0 {
			return languageArgument(v[0])
		}
	case map[string]any:
		for _, key := range []string{"code", "lang", "name"} {
			if text := strings.TrimSpace(str(v[key])); text != "" {
				return text
			}
		}
	}
	return ""
}

func mentions(text, value string) bool {
	match, _ := regexp.MatchString(`(?i)\b`+regexp.QuoteMeta(value)+`\b`, text)
	return match
}

func knownSubtitle(history []Message, requested, userText string) string {
historySearch:
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		switch {
		case m.Role == "tool" && m.Name == "list_subtitles":
			var listing media.SubtitleListing
			if json.Unmarshal([]byte(m.Text), &listing) != nil {
				_ = json.Unmarshal([]byte(m.Text), &listing.Subtitles)
			}
			if listing.Subtitles == nil {
				continue
			}
			for _, track := range listing.Subtitles {
				if requested != "" && strings.EqualFold(requested, track.Code) ||
					requested == "" && mentions(userText, track.Code) {
					return track.Code
				}
			}
			for _, track := range listing.Subtitles {
				base, _, _ := strings.Cut(track.Name, "(")
				base = strings.TrimSpace(base)
				if requested != "" && (strings.EqualFold(requested, track.Name) || strings.EqualFold(requested, base)) ||
					requested == "" && base != "" && (mentions(userText, base) || strings.Contains(userText, base) && !asciiLetters.MatchString(base)) {
					return track.Code
				}
			}
			if requested == "" && len(listing.Subtitles) == 1 {
				return listing.Subtitles[0].Code
			}
			break historySearch
		case m.Role == "assistant" && requested == "":
			for _, call := range m.Calls {
				var args fields
				if json.Unmarshal(call.Args, &args) == nil {
					if lang := languageArgument(args["lang"]); lang != "" {
						return lang
					}
				}
			}
		}
	}
	if requested == "" {
		for _, pattern := range []*regexp.Regexp{beforeSubtitle, afterSubtitle} {
			if match := pattern.FindStringSubmatch(userText); len(match) > 1 {
				return match[1]
			}
		}
	}
	return ""
}

func cleanupFiles(history []Message, userText string) []string {
	if temporaryCleanup.MatchString(userText) {
		for i := len(history) - 1; i >= 0; i-- {
			if result, ok := conversionResult(history[i]); ok {
				var names []string
				for _, name := range result.Temporary {
					if name != result.File && !slices.Contains(result.Files, name) && !slices.Contains(result.Existing, name) {
						names = append(names, name)
					}
				}
				return names[:min(20, len(names))]
			}
		}
		return nil
	}
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Role != "tool" {
			continue
		}
		if fullCleanup.MatchString(userText) && m.Name == "list_downloads" {
			var listing media.DownloadListing
			if json.Unmarshal([]byte(m.Text), &listing) != nil {
				_ = json.Unmarshal([]byte(m.Text), &listing.Files)
			}
			if listing.Files != nil {
				var names []string
				for _, entry := range listing.Files[:min(20, len(listing.Files))] {
					names = append(names, entry.Name)
				}
				return names
			}
		}
	}
	return nil
}

func conversionResult(message Message) (media.ConversionResult, bool) {
	var result media.ConversionResult
	if message.Role != "tool" || (message.Name != "download_with_hardsub" && message.Name != "reencode_mp4") {
		return result, false
	}
	err := json.Unmarshal([]byte(message.Text), &result)
	return result, err == nil && (result.Temporary != nil || result.Existing != nil)
}

func deletesConversionFiles(history []Message, args json.RawMessage) bool {
	var selection struct{ Files []any }
	if json.Unmarshal(args, &selection) != nil {
		return false
	}
	for _, message := range history {
		if result, ok := conversionResult(message); ok {
			for _, entry := range selection.Files {
				name, ok := entry.(string)
				if ok && (slices.Contains(result.Temporary, name) || slices.Contains(result.Existing, name) ||
					slices.Contains(result.Files, name) || name == result.File) {
					return true
				}
			}
		}
	}
	return false
}

func parseVideoHeight(value string) int {
	switch strings.ToLower(value) {
	case "2k", "qhd":
		return 1440
	case "4k", "uhd":
		return 2160
	case "8k":
		return 4320
	}
	if match := heightValue.FindStringSubmatch(value); len(match) > 1 {
		height, _ := strconv.Atoi(match[1])
		if height >= 144 && height <= 4320 {
			return height
		}
	}
	return 0
}

func requestedFormat(text string, allowPair bool) string {
	if match := namedFormat.FindStringSubmatch(text); len(match) > 1 && strings.ContainsAny(match[1], "0123456789") && !exactHeight.MatchString(match[1]) {
		return match[1]
	}
	if allowPair {
		if match := pairedFormat.FindStringSubmatch(text); len(match) > 1 {
			return match[1]
		}
	}
	return ""
}

func applyRequestedHeight(args map[string]any, text string) bool {
	matches := exactHeight.FindAllStringSubmatch(text, 2)
	if len(matches) != 1 {
		return false
	}
	m := matches[0]
	height := parseVideoHeight(m[2])
	if height == 0 {
		return false
	}
	// Keep an independently supplied ceiling for both preferred and exact requests.
	if strings.HasPrefix(strings.ToLower(m[1]), "exact") {
		args["height"] = height
		args["exact_height"] = true
	} else if m[1] != "" || m[3] != "" {
		delete(args, "height")
		delete(args, "exact_height")
		args["max_height"] = height
	} else {
		args["height"] = height
	}
	delete(args, "format_code")
	return true
}
