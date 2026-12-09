// Package media owns tool invocations. Its public operations take typed user choices.
package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Runner struct {
	ToolsDir               string
	CacheDir               string
	OnProgress             func(string)
	formatMu               sync.Mutex
	formatURL, formatTable string
	formatContext          Context
	mu                     sync.Mutex
}
type Context struct{ Folder, Browser, Proxy string }

func validURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && len(s) <= 2048 && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0
}
func (c Context) options() ([]string, error) {
	if !slices.Contains([]string{"", "chrome", "brave", "firefox", "safari"}, c.Browser) {
		return nil, errors.New("invalid browser")
	}
	a := []string{"--ignore-config", "--no-plugin-dirs", "--no-playlist", "--no-progress", "--remote-components", "ejs:github"}
	if c.Browser != "" {
		a = append(a, "--cookies-from-browser", c.Browser)
	}
	if c.Proxy != "" {
		u, e := url.Parse(c.Proxy)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || !slices.Contains([]string{"socks4", "socks4a", "socks5", "socks5h", "http", "https"}, u.Scheme) {
			return nil, errors.New("invalid proxy")
		}
		a = append(a, "--proxy", c.Proxy)
	}
	return a, nil
}
func validName(s string) bool {
	return len(s) > 0 && len(s) <= 255 && filepath.IsLocal(s) && s != "." && !strings.ContainsAny(s, "/\\") && strings.IndexFunc(s, unicode.IsControl) < 0
}
func openFolder(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) {
		return nil, ValidationError("Select a download folder in the app first.")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, &diagnosticError{detail: "Cannot open the download folder.", cause: err}
	}
	return root, nil
}

type File struct {
	Name     string    `json:"name"`
	Size     int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
	SizeMB   float64   `json:"size_mb"`
	IsVideo  bool      `json:"is_video"`
}

var videoExtensions = []string{".mp4", ".webm", ".mkv", ".avi", ".mov", ".flv", ".wmv", ".m4v"}
var audioExtensions = []string{".mp3", ".m4a", ".opus", ".flac", ".wav", ".aac", ".ogg", ".weba", ".wma", ".alac", ".mka"}

type DownloadListing struct {
	OK     bool   `json:"ok"`
	Folder string `json:"folder"`
	Total  int    `json:"total_files"`
	Files  []File `json:"files"`
}

func List(folder string) ([]File, error) {
	files, _, err := ListWithCount(folder)
	return files, err
}

func ListWithCount(folder string) ([]File, int, error) {
	files, err := folderFiles(folder)
	return files[:min(50, len(files))], len(files), err
}

func folderFiles(folder string) ([]File, error) {
	root, e := openFolder(folder)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	entries, e := fs.ReadDir(root.FS(), ".")
	if e != nil {
		return nil, &diagnosticError{detail: "Cannot read the download folder.", cause: e}
	}
	files := make([]File, 0)
	for _, f := range entries {
		if f.Type().IsRegular() && !strings.HasPrefix(f.Name(), ".") && validName(f.Name()) {
			st, e := root.Lstat(f.Name())
			if e == nil && st.Mode().IsRegular() {
				files = append(files, File{
					Name: f.Name(), Size: st.Size(), Modified: st.ModTime(),
					SizeMB:  math.Round(float64(st.Size())*10/(1<<20)) / 10,
					IsVideo: slices.Contains(videoExtensions, strings.ToLower(filepath.Ext(f.Name()))),
				})
			}
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Modified.After(files[j].Modified) })
	return files, nil
}

func Delete(folder string, names []string) error {
	if len(names) == 0 || len(names) > 20 {
		return errors.New("select 1 to 20 files")
	}
	root, e := openFolder(folder)
	if e != nil {
		return e
	}
	defer root.Close()
	for _, n := range names {
		if !validName(n) {
			return errors.New("invalid file name")
		}
		f, e := root.Lstat(n)
		if e != nil || !f.Mode().IsRegular() {
			return errors.New("expected a regular file")
		}
	}
	for _, n := range names {
		if e := root.Remove(n); e != nil {
			return e
		}
	}
	return nil
}

type DeleteResult struct {
	OK      bool     `json:"ok"`
	Deleted []string `json:"deleted"`
	Skipped []string `json:"skipped"`
}

func DeleteFiles(ctx context.Context, folder string, names []string) (DeleteResult, error) {
	if len(names) == 0 || len(names) > 20 {
		return DeleteResult{}, ValidationError(`"files" must be a list of 1 to 20 file names.`)
	}
	root, e := openFolder(folder)
	if e != nil {
		return DeleteResult{}, e
	}
	defer root.Close()
	result := DeleteResult{OK: true, Deleted: []string{}, Skipped: []string{}}
	for _, name := range names {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		name = strings.TrimSpace(name)
		var reason string
		if !validName(name) {
			reason = "invalid file name"
		} else if info, err := root.Lstat(name); errors.Is(err, os.ErrNotExist) {
			reason = "not found"
		} else if err != nil {
			reason = "cannot inspect file"
		} else if !info.Mode().IsRegular() {
			reason = "not a regular file"
		} else if err := root.Remove(name); err != nil {
			reason = "cannot delete file"
		}
		if reason != "" {
			result.Skipped = append(result.Skipped, fmt.Sprintf("%s (%s)", name, reason))
			continue
		}
		result.Deleted = append(result.Deleted, name)
	}
	return result, nil
}

type limitedOutput struct{ data []byte }

func (w *limitedOutput) Write(p []byte) (int, error) {
	if len(w.data)+len(p) > 4<<20 {
		return 0, errors.New("tool output exceeded limit")
	}
	w.data = append(w.data, p...)
	return len(p), nil
}
func (r *Runner) ToolPath(tool string) (string, error) {
	if r.ToolsDir != "" && !filepath.IsAbs(r.ToolsDir) {
		return "", errors.New("invalid bundled tools directory")
	}
	for _, dir := range r.toolSearchPaths() {
		if path, err := exec.LookPath(filepath.Join(dir, tool)); err == nil {
			return path, nil
		}
	}
	return "", exec.ErrNotFound
}

func (r *Runner) run(ctx context.Context, tool, dir string, args []string, input ...*os.File) ([]byte, error) {
	output, err := r.runTool(ctx, tool, dir, args, input...)
	if err != nil {
		return nil, err
	}
	return output.stdout, nil
}

type toolOutput struct {
	stdout []byte
	stderr []byte
}

func (r *Runner) runTool(ctx context.Context, tool, dir string, args []string, input ...*os.File) (toolOutput, error) {
	if err := ctx.Err(); err != nil {
		return toolOutput{}, err
	}
	bin, err := r.ToolPath(tool)
	if err != nil {
		return toolOutput{}, fmt.Errorf("%s failed: %w", tool, err)
	}
	proxyIndex := slices.Index(args, "--proxy")
	httpProxy := tool == "yt-dlp" && proxyIndex >= 0 && proxyIndex+1 < len(args) && strings.HasPrefix(args[proxyIndex+1], "http://")
	showProgress := tool == "yt-dlp" && r.OnProgress != nil && !slices.Contains(args, "--dump-json") && !slices.Contains(args, "--skip-download")
	if tool == "yt-dlp" {
		if r.CacheDir != "" {
			args = append([]string{"--cache-dir", filepath.Join(r.CacheDir, "yt-dlp")}, args...)
		} else {
			args = append([]string{"--no-cache-dir"}, args...)
		}
	}
	if showProgress {
		args = slices.DeleteFunc(args, func(s string) bool { return s == "--no-progress" })
		args = append([]string{"--progress", "--newline", "--progress-template", "download:vidbutler-progress:%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s|%(progress._total_bytes_str)s|%(progress._total_bytes_estimate_str)s"}, args...)
	}
	duration, _ := ctx.Value(encodeDuration{}).(float64)
	encodeProgress := tool == "ffmpeg" && duration > 0 && r.OnProgress != nil
	if encodeProgress {
		args = append([]string{"-progress", "pipe:1", "-nostats"}, args...)
	}
	scratchRoot := os.TempDir()
	if r.CacheDir != "" {
		scratchRoot = filepath.Join(r.CacheDir, "scratch")
		if err := os.MkdirAll(scratchRoot, 0700); err != nil {
			return toolOutput{}, fmt.Errorf("could not create tool scratch directory: %w", err)
		}
	}
	scratchRoot, err = filepath.Abs(scratchRoot)
	if err != nil {
		return toolOutput{}, fmt.Errorf("could not resolve tool scratch directory: %w", err)
	}
	scratch, err := os.MkdirTemp(scratchRoot, "vidbutler-tool-")
	if err != nil {
		return toolOutput{}, fmt.Errorf("could not create tool scratch directory: %w", err)
	}
	defer os.RemoveAll(scratch)

	cmd := exec.CommandContext(ctx, bin, args...)
	contain(cmd)
	if len(input) > 0 {
		cmd.Stdin = input[0]
	}
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(cmd.Environ(), "PATH="+strings.Join(r.toolSearchPaths(), string(os.PathListSeparator)),
		"TMPDIR="+scratch, "TMP="+scratch, "TEMP="+scratch)
	if httpProxy {
		cmd.Env = append(cmd.Environ(), "NO_PROXY=", "no_proxy=")
	}
	if r.CacheDir != "" {
		cmd.Env = append(cmd.Environ(), "DENO_DIR="+filepath.Join(r.CacheDir, "deno"))
	}
	var out limitedOutput
	cmd.Stdout = &out
	var diagnostics tailBuffer
	cmd.Stderr = &diagnostics
	if showProgress || encodeProgress {
		cmd.Stdout = &progressWriter{emit: r.OnProgress, duration: duration}
	}
	e := cmd.Run()
	output := toolOutput{stdout: out.data, stderr: diagnostics}
	if e != nil {
		if ctx.Err() != nil {
			return output, ctx.Err()
		}
		if videoFailure.Match(diagnostics) {
			return output, errVideoEncoder
		}
		if audioFailure.Match(diagnostics) {
			return output, errAudioEncoder
		}
		if detail := safeDiagnostic(diagnostics); detail != "" {
			diagnostic := &diagnosticError{tool: tool, detail: detail, cause: e}
			if tool == "yt-dlp" {
				diagnostic.cookies = classifyCookieAccess(args, diagnostics)
			}
			return output, diagnostic
		}
		return output, fmt.Errorf("%s failed: %w", tool, e)
	}
	return output, nil
}

type Info struct {
	OK       bool   `json:"ok"`
	Title    string `json:"title"`
	Duration string `json:"duration"`
	Uploader string `json:"uploader"`
	Live     bool   `json:"is_live"`
}

func (r *Runner) Info(ctx context.Context, c Context, link string) (Info, error) {
	m, e := r.metadata(ctx, c, link)
	m.Info.OK = e == nil
	if m.DurationString != "" {
		m.Info.Duration = m.DurationString
	} else if m.DurationSeconds != nil && *m.DurationSeconds >= 0 && *m.DurationSeconds < math.MaxInt64 {
		m.Info.Duration = displayDuration(math.Round(*m.DurationSeconds))
	} else {
		m.Info.Duration = "NA"
	}
	return m.Info, e
}

// withOutput stages all sidecars privately and publishes a single completed file without overwriting existing files.
func (r *Runner) withOutput(ctx context.Context, c Context, work func(string) error) (string, error) {
	files, e := r.stage(ctx, c, work)
	if e != nil {
		return "", e
	}
	return files[0], nil
}
func (r *Runner) Audio(ctx context.Context, c Context, name, format string) (string, error) {
	if format == "" {
		format = "best"
	}
	encoding := map[string][]string{
		"mp3":  {"-c:a", "libmp3lame", "-q:a", "2"},
		"m4a":  {"-c:a", "aac", "-b:a", "192k"},
		"opus": {"-c:a", "libopus", "-b:a", "160k"},
		"flac": {"-c:a", "flac"},
		"wav":  {"-c:a", "pcm_s16le"},
		"best": {"-c:a", "copy"},
	}[format]
	if encoding == nil {
		return "", errors.New("invalid audio format")
	}
	var outputName string
	files, err := r.stageFiles(ctx, c, func(dir string) error {
		ext := format
		name, e := resolveMediaFile(c.Folder, name)
		if e != nil {
			return e
		}
		input, e := openInput(c.Folder, name)
		if e != nil {
			return e
		}
		defer input.Close()
		native, e := r.runProbe(ctx, input, []string{"-select_streams", "a:0", "-show_entries", "stream=codec_name,duration:format=duration", "-of", "json"})
		if e != nil {
			return e
		}
		var probe struct {
			Streams []struct {
				Codec    string `json:"codec_name"`
				Duration string
			}
			Format struct{ Duration string }
		}
		if e = json.Unmarshal(native, &probe); e != nil {
			return e
		}
		if len(probe.Streams) == 0 || probe.Streams[0].Codec == "" {
			return ValidationError(fmt.Sprintf("No audio stream found in %q.", name))
		}
		stream := probe.Streams[0]
		duration, _ := strconv.ParseFloat(stream.Duration, 64)
		if !(duration > 0 && duration < math.MaxInt64) {
			duration, _ = strconv.ParseFloat(probe.Format.Duration, 64)
		}
		if duration > 0 && duration < math.MaxInt64 {
			ctx = context.WithValue(ctx, encodeDuration{}, duration)
		}
		if _, e = input.Seek(0, 0); e != nil {
			return e
		}
		audioCodec := strings.ToLower(stream.Codec)
		nativeExt := map[string]string{"aac": "m4a", "alac": "m4a", "mp3": "mp3", "opus": "opus", "flac": "flac", "vorbis": "ogg", "wav": "wav"}[audioCodec]
		if strings.HasPrefix(audioCodec, "pcm_") {
			nativeExt = "wav"
		}
		audioArgs := encoding
		if format == "best" {
			ext = nativeExt
			if ext == "" {
				ext = "m4a"
			}
		} else if format != "wav" && nativeExt == format && audioCodec != "alac" {
			audioArgs = []string{"-c:a", "copy"}
		}
		base := strings.TrimSuffix(name, filepath.Ext(name))
		outputName = base + "." + ext
		args := append(inputArgs(), "-map", "0:a:0", "-vn")
		args = append(args, audioArgs...)
		_, e = r.run(ctx, "ffmpeg", dir, append(args, "-n", filepath.Join(dir, outputName)), input)
		return e
	}, func(root *os.Root, dir string, entries []os.DirEntry) ([]string, error) {
		files, err := publishOutputs(ctx, root, dir, entries, nil, nil)
		if !(errors.Is(err, errOutputConflict) || errors.Is(err, os.ErrExist)) || len(entries) != 1 || entries[0].Name() != outputName {
			return files, err
		}
		ext := filepath.Ext(outputName)
		alternate := strings.TrimSuffix(outputName, ext) + "_audio" + ext
		stage := filepath.Base(dir)
		if err := root.Rename(filepath.Join(stage, outputName), filepath.Join(stage, alternate)); err != nil {
			return nil, err
		}
		entries, err = os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		return publishOutputs(ctx, root, dir, entries, nil, nil)
	})
	if err != nil {
		return "", err
	}
	return files[0], nil
}
