package ai

import (
	"encoding/json"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

var webURLs = regexp.MustCompile("(?i)https?://[^\\s<>\"'`]+")
var exactHeight = regexp.MustCompile(`(?i)\b(?:(up to|at most|no higher than|no more than|max(?:imum)?|under)\s+)?(?:\d{3,5}\s*[x×]\s*)?([0-9]{3,4}p|[248]k|qhd|uhd)(\s+or (?:lower|less|below)\b)?\b`)
var namedFormat = regexp.MustCompile(`(?i)\bformats?\s+(?:(?:codes?|ids?)\s+)?([0-9a-z_-]+(?:\+[0-9a-z_-]+)?)`)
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
			for _, u := range webURLs.FindAllString(m.Text, -1) {
				if canonicalURL(u) == target || canonicalURL(strings.TrimRight(u, ".,;:!?)]}")) == target {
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
		for _, raw := range webURLs.FindAllString(history[i].Text, -1) {
			if u := canonicalURL(strings.TrimRight(raw, ".,;:!?)]}")); u != "" {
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
	set := func(key string, aliases ...string) {
		if _, ok := properties[key]; !ok {
			return
		}
		for _, alias := range aliases {
			if v, ok := args[alias].(string); ok && strings.TrimSpace(v) != "" {
				if _, supplied := args[key]; !supplied {
					args[key] = strings.TrimSpace(v)
				}
				delete(args, alias)
			}
		}
	}
	set("url", "link", "video_url", "uri", "target_url", "webpage_url")
	set("file", "filename", "file_name", "video_file", "filePath", "file_path")
	set("lang", "language", "subtitle", "subtitle_lang", "subtitleLang", "language_code")
	if _, ok := properties["lang"]; ok {
		if values, ok := args["subtitles"].([]any); ok && len(values) == 1 {
			if value, ok := values[0].(string); ok {
				if args["lang"] == nil {
					args["lang"] = value
				}
				delete(args, "subtitles")
			}
		}
	}
	if _, ok := properties["url"]; ok && args["url"] == nil {
		if u := previousURL(history); u != "" {
			args["url"] = u
		}
	}
	var userText string
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			userText = history[i].Text
			break
		}
	}
	if _, ok := properties["file"]; ok && args["file"] == nil {
		if file := previousFile(history, userText); file != "" {
			args["file"] = file
		}
	}
	if _, ok := properties["lang"]; ok {
		requested, _ := args["lang"].(string)
		if code := knownSubtitle(history, requested, userText); code != "" {
			args["lang"] = code
		}
	}
	request := webURLs.ReplaceAllString(userText, " ")
	if tool.Name == "download_video" || tool.Name == "download_section" && args["media_type"] == "video" {
		applyRequestedHeight(args, request)
	}
	if tool.Name == "download_video" {
		if code := namedFormat.FindStringSubmatch(request); len(code) > 0 && strings.ContainsAny(code[1], "0123456789") && !exactHeight.MatchString(code[1]) {
			args["format_code"] = code[1]
		}
	}
	inferredDelete := false
	if tool.Name == "delete_files" {
		set("files", "file", "filename", "name")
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

func knownSubtitle(history []Message, requested, userText string) string {
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Role != "tool" || m.Name != "list_subtitles" {
			continue
		}
		var tracks []struct{ Code, Name string }
		if json.Unmarshal([]byte(m.Text), &tracks) != nil {
			return ""
		}
		matched := ""
		for _, track := range tracks {
			if requested != "" && strings.EqualFold(requested, track.Code) {
				return track.Code
			}
			if track.Name != "" && (strings.EqualFold(requested, track.Name) || requested == "" && strings.Contains(strings.ToLower(userText), strings.ToLower(track.Name))) {
				if matched != "" && matched != track.Code {
					return ""
				}
				matched = track.Code
			}
		}
		return matched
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
			var listed []struct{ Name string }
			if json.Unmarshal([]byte(m.Text), &listed) == nil {
				var names []string
				for _, entry := range listed[:min(20, len(listed))] {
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
	var selection struct{ Files []string }
	if json.Unmarshal(args, &selection) != nil {
		return false
	}
	for _, message := range history {
		if result, ok := conversionResult(message); ok {
			for _, name := range selection.Files {
				if slices.Contains(result.Temporary, name) || slices.Contains(result.Existing, name) || slices.Contains(result.Files, name) || name == result.File {
					return true
				}
			}
		}
	}
	return false
}

func applyRequestedHeight(args map[string]any, text string) {
	matches := exactHeight.FindAllStringSubmatch(text, 2)
	if len(matches) != 1 {
		return
	}
	m := matches[0]
	height, ok := map[string]int{"2k": 1440, "qhd": 1440, "4k": 2160, "uhd": 2160, "8k": 4320}[strings.ToLower(m[2])]
	if !ok {
		height, _ = strconv.Atoi(strings.TrimRight(strings.ToLower(m[2]), "p"))
	}
	if height < 144 || height > 4320 {
		return
	}
	delete(args, "height")
	delete(args, "max_height")
	if m[1] != "" || m[3] != "" {
		args["max_height"] = height
	} else {
		args["height"] = height
	}
	delete(args, "format_code")
}
