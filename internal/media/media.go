// Package media owns tool invocations. Its public operations take typed user choices.
package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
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
	return len(s) > 0 && len(s) <= 255 && filepath.IsLocal(s) && s != "." && !strings.ContainsAny(s, "/\\:") && strings.IndexFunc(s, unicode.IsControl) < 0
}
func openFolder(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("select an absolute download folder")
	}
	return os.OpenRoot(path)
}

type File struct {
	Name     string    `json:"name"`
	Size     int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
}

func List(folder string) ([]File, error) {
	files, _, err := ListWithCount(folder)
	return files, err
}

func ListWithCount(folder string) ([]File, int, error) {
	root, e := openFolder(folder)
	if e != nil {
		return nil, 0, e
	}
	defer root.Close()
	entries, e := fs.ReadDir(root.FS(), ".")
	if e != nil {
		return nil, 0, e
	}
	files := make([]File, 0)
	for _, f := range entries {
		if f.Type().IsRegular() && !strings.HasPrefix(f.Name(), ".") && validName(f.Name()) {
			st, e := root.Lstat(f.Name())
			if e == nil && st.Mode().IsRegular() {
				files = append(files, File{f.Name(), st.Size(), st.ModTime()})
			}
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Modified.After(files[j].Modified) })
	return files[:min(50, len(files))], len(files), nil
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
	Deleted []string `json:"deleted"`
	Skipped []string `json:"skipped"`
}

func DeleteFiles(ctx context.Context, folder string, names []string) (DeleteResult, error) {
	if len(names) == 0 || len(names) > 20 {
		return DeleteResult{}, errors.New("select 1 to 20 files")
	}
	for _, name := range names {
		if !validName(name) {
			return DeleteResult{}, errors.New("invalid file name")
		}
	}
	root, e := openFolder(folder)
	if e != nil {
		return DeleteResult{}, e
	}
	defer root.Close()
	result := DeleteResult{Deleted: []string{}, Skipped: []string{}}
	for _, name := range names {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		info, e := root.Lstat(name)
		if e != nil || !info.Mode().IsRegular() {
			result.Skipped = append(result.Skipped, name)
			continue
		}
		if e := root.Remove(name); e != nil {
			result.Skipped = append(result.Skipped, name)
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
	if r.ToolsDir != "" {
		if !filepath.IsAbs(r.ToolsDir) {
			return "", errors.New("invalid bundled tools directory")
		}
		candidate := filepath.Join(r.ToolsDir, tool)
		if p, e := exec.LookPath(candidate); e == nil {
			return p, nil
		}
	}
	return exec.LookPath(tool)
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
	hasProxy := slices.Contains(args, "--proxy")
	showProgress := tool == "yt-dlp" && r.OnProgress != nil && !slices.Contains(args, "--dump-single-json") && !slices.Contains(args, "--skip-download")
	if tool == "yt-dlp" {
		if r.CacheDir != "" {
			args = append([]string{"--cache-dir", filepath.Join(r.CacheDir, "yt-dlp")}, args...)
		} else {
			args = append([]string{"--no-cache-dir"}, args...)
		}
	}
	if showProgress {
		args = slices.DeleteFunc(args, func(s string) bool { return s == "--no-progress" })
		args = append([]string{"--progress", "--newline", "--progress-template", "download:vidbutler-progress:%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s"}, args...)
	}
	duration, _ := ctx.Value(encodeDuration{}).(float64)
	encodeProgress := tool == "ffmpeg" && duration > 0 && r.OnProgress != nil
	if encodeProgress {
		args = append([]string{"-progress", "pipe:1", "-nostats"}, args...)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	contain(cmd)
	if len(input) > 0 {
		cmd.Stdin = input[0]
	}
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	if r.ToolsDir != "" {
		cmd.Env = append(cmd.Environ(), "PATH="+r.ToolsDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	if hasProxy {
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
	Title    string  `json:"title"`
	Duration float64 `json:"duration"`
	Uploader string  `json:"uploader"`
	Live     bool    `json:"is_live"`
}

func (r *Runner) Info(ctx context.Context, c Context, link string) (Info, error) {
	m, e := r.metadata(ctx, c, link)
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
	codec := map[string]string{"mp3": "libmp3lame", "m4a": "aac", "opus": "libopus", "flac": "flac", "wav": "pcm_s16le", "best": "copy"}[format]
	if codec == "" {
		return "", errors.New("invalid audio format")
	}
	ext := format

	return r.withOutput(ctx, c, func(dir string) error {
		input, e := openInput(c.Folder, name)
		if e != nil {
			return e
		}
		defer input.Close()
		native, e := r.run(ctx, "ffprobe", "", append(inputArgs(), "-select_streams", "a:0", "-show_entries", "stream=codec_name", "-of", "default=nw=1:nk=1"), input)
		if e != nil {
			return e
		}
		if _, e = input.Seek(0, 0); e != nil {
			return e
		}
		audioCodec := strings.TrimSpace(string(native))
		nativeExt := map[string]string{"aac": "m4a", "alac": "m4a", "mp3": "mp3", "opus": "opus", "flac": "flac", "vorbis": "ogg"}[audioCodec]
		if strings.HasPrefix(audioCodec, "pcm_") {
			nativeExt = "wav"
		}
		if format == "best" {
			ext = nativeExt
			if ext == "" {
				ext = "mka"
			}
		} else if nativeExt == format && audioCodec != "alac" {
			codec = "copy"
		}
		out := strings.TrimSuffix(name, filepath.Ext(name)) + "." + ext
		_, e = r.run(ctx, "ffmpeg", dir, append(inputArgs(), "-map", "0:a:0", "-vn", "-c:a", codec, "-n", filepath.Join(dir, out)), input)
		return e
	})
}
