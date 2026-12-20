package media

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Keep the JSON-escaped title last so pipes and newlines in titles are harmless.
const progressItem = "|%(info.playlist_autonumber)s|%(info.n_entries)s|%(info.playlist_index)s|%(info.title)j"
const downloadTemplate = "download:vidbutler-progress:%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s|%(progress._total_bytes_str)s|%(progress._total_bytes_estimate_str)s|%(progress._downloaded_bytes_str)s" + progressItem
const processingTemplate = "postprocess:vidbutler-process:%(progress.status)s|%(progress.postprocessor)s" + progressItem

type transferPositionKey struct{}
type transferPosition struct {
	Current int `json:"current"`
	Total   int `json:"total"`
}
type transferInfo struct {
	transferPosition
	Index      int    `json:"index"`
	Title      string `json:"title"`
	Downloaded string `json:"downloaded,omitempty"`
}

type encodeDuration struct{}
type progressWriter struct {
	position          transferPosition
	line              []byte
	discard           bool
	emit              func(string)
	duration, elapsed float64
	speed             string
}

var rate = regexp.MustCompile(`^[0-9.]+(?:[KMGTPE]?i?B/s|x)$`)
var eta = regexp.MustCompile(`^[0-9]{1,4}(?::[0-9]{2}){1,2}$`)
var byteSize = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?(?:[KMGTPE]i?)?B$`)

func clockTime(s float64) string {
	seconds := int(math.Round(s))
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}
func (w *progressWriter) emitTransfer(status, downloaded string, fields []string) {
	info := transferInfo{transferPosition: w.position}
	if info.Total == 0 {
		info.Current, _ = strconv.Atoi(fields[0])
		info.Total, _ = strconv.Atoi(fields[1])
	}
	info.Index, _ = strconv.Atoi(fields[2])
	if json.Unmarshal([]byte(fields[3]), &info.Title) != nil {
		info.Title = ""
	}
	if byteSize.MatchString(downloaded) {
		info.Downloaded = downloaded
	}
	data, _ := json.Marshal(info)
	w.emit(status + "\t" + string(data))
}

func (w *progressWriter) parse(line string) {
	if val, ok := strings.CutPrefix(line, "vidbutler-process:started|"); ok {
		fields := strings.SplitN(val, "|", 5)
		if len(fields) != 5 {
			return
		}
		switch fields[0] {
		case "Merger":
			w.emitTransfer("[merging]", "", fields[1:])
		case "ExtractAudio", "VideoConvertor", "VideoRemuxer":
			w.emitTransfer("[converting]", "", fields[1:])
		}
		return
	}
	if val, ok := strings.CutPrefix(line, "vidbutler-progress:"); ok {
		cols := strings.SplitN(val, "|", 10)
		pct, e := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(cols[0]), "%"), 64)
		s := "[download]"
		if e == nil && pct >= 0 && pct <= 100 {
			s = fmt.Sprintf("[download] %.1f%%", pct)
		} else if len(cols) != 10 || !byteSize.MatchString(strings.TrimSpace(cols[5])) {
			return
		}
		if len(cols) >= 5 {
			size, estimate := strings.TrimSpace(cols[3]), strings.TrimSpace(cols[4])
			if byteSize.MatchString(size) {
				s += " of " + size
			} else if byteSize.MatchString(estimate) {
				s += " of ~" + estimate
			}
		}
		if len(cols) >= 3 {
			speed := strings.TrimSpace(cols[1])
			if rate.MatchString(speed) {
				s += " at " + speed
			}
			v := strings.TrimSpace(cols[2])
			if eta.MatchString(v) {
				s += " ETA " + v
			}
		}
		if len(cols) == 10 {
			w.emitTransfer(s, strings.TrimSpace(cols[5]), cols[6:])
		} else {
			w.emit(s)
		}
		return
	}
	if w.duration <= 0 {
		return
	}
	key, value, _ := strings.Cut(line, "=")
	switch key {
	case "out_time_us":
		us, e := strconv.ParseInt(value, 10, 64)
		if e == nil {
			w.elapsed = max(0, float64(us)/1e6)
		}
	case "speed":
		w.speed = strings.TrimSpace(value)
	case "progress":
		s := fmt.Sprintf("[ffmpeg] %.1f%% of ~%s (%s)", min(100, 100*w.elapsed/w.duration), clockTime(w.duration), clockTime(w.elapsed))
		if rate.MatchString(w.speed) {
			s += " at " + w.speed
			v, _ := strconv.ParseFloat(strings.TrimSuffix(w.speed, "x"), 64)
			if v > 0 {
				s += " ETA " + clockTime(max(0, w.duration-w.elapsed)/v)
			}
		}
		w.emit(s)
	}
}
func (w *progressWriter) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		p := data
		if i >= 0 {
			p = data[:i]
		}
		if !w.discard && len(w.line)+len(p) <= 16*1024 {
			w.line = append(w.line, p...)
		} else {
			w.discard = true
		}
		if i < 0 {
			break
		}
		if !w.discard {
			w.parse(strings.TrimSpace(string(w.line)))
		}
		w.line = w.line[:0]
		w.discard = false
		data = data[i+1:]
	}
	return n, nil
}

var missingCookieDB = regexp.MustCompile(`(?i)could not find (chrome|chromium|brave|firefox|safari) cookies database`)
var httpStatus = regexp.MustCompile(`(?i)HTTP (?:Error |status(?: code)? )?([1-5][0-9]{2})\b`)

type diagnosticError struct {
	tool, detail string
	cause        error
	cookies      CookieAccess
}

func (e *diagnosticError) Error() string { return fmt.Sprintf("%s: %s: %v", e.tool, e.detail, e.cause) }
func (e *diagnosticError) Unwrap() error { return e.cause }

// Diagnostic returns only errors whose text is safe to show in chat.
func Diagnostic(err error) string {
	var diag *diagnosticError
	var validation ValidationError
	switch {
	case errors.As(err, &validation):
		return validation.Error()
	case errors.As(err, &diag):
		return diag.detail
	case errors.Is(err, errMissingSubtitlesFilter):
		return errMissingSubtitlesFilter.Error()
	case errors.Is(err, errNoOutput), errors.Is(err, errOutputConflict), errors.Is(err, ErrSubtitleNotSaved), errors.Is(err, ErrSubtitleUnavailable), errors.Is(err, ErrFormatResolutionConflict):
		return err.Error()
	default:
		return ""
	}
}

func safeDiagnostic(b []byte) string {
	if m := missingCookieDB.Find(b); m != nil {
		return string(m)
	}
	s := strings.ToLower(string(b))
	if strings.Contains(s, "cookie") && (strings.Contains(s, "permission denied") || strings.Contains(s, "operation not permitted") || strings.Contains(s, "full disk access")) {
		return "browser cookies: permission denied"
	}
	if m := httpStatus.FindSubmatch(b); m != nil {
		return "HTTP " + string(m[1])
	}
	for _, msg := range []string{"requested format is not available", "video unavailable", "unsupported url", "no space left on device", "permission denied", "invalid data found when processing input", "connection refused", "timed out"} {
		if strings.Contains(s, msg) {
			return msg
		}
	}
	return ""
}
