package desktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"

	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
)

type view = map[string]any
type activeTask struct {
	window     application.Window
	cancel     context.CancelFunc
	ai         bool
	approvalID string
	answer     chan bool
}
type Desktop struct {
	cleanupFolder string
	cleanupOwner  uint
	offered       map[string]os.FileInfo
	reusedFolder  string
	reusedOwner   uint
	reused        map[string]os.FileInfo
	core          *backend.Backend
	profile       string
	build         BuildInfo
	packaging     packaging
	updates       *appUpdates
	mu            sync.Mutex
	task          *activeTask
}

func window(ctx context.Context) (application.Window, error) {
	w, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || w == nil {
		return nil, errors.New("desktop window required")
	}
	return w, nil
}
func (d *Desktop) begin(ctx context.Context, isAI bool) (context.Context, *activeTask, func(), error) {
	w, e := window(ctx)
	if e != nil {
		return nil, nil, nil, e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.task != nil {
		return nil, nil, nil, errors.New("another operation is running")
	}
	ctx, cancel := context.WithCancel(ctx)
	t := &activeTask{window: w, cancel: cancel, ai: isAI}
	d.task = t
	return ctx, t, func() {
		cancel()
		d.mu.Lock()
		if d.task == t {
			d.task = nil
		}
		d.mu.Unlock()
	}, nil
}
func (d *Desktop) cancelWindow(w application.Window) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if w != nil && d.cleanupOwner == w.ID() {
		d.offered = nil
	}
	if w != nil && d.reusedOwner == w.ID() {
		d.reused = nil
	}
	if d.task == nil || w == nil || d.task.window.ID() != w.ID() {
		return false
	}
	d.task.cancel()
	return true
}
func (d *Desktop) Cancel(ctx context.Context) bool { w, _ := window(ctx); return d.cancelWindow(w) }
func (d *Desktop) Confirm(ctx context.Context, id string, allow bool) bool {
	w, e := window(ctx)
	if e != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.task
	if t == nil || w.ID() != t.window.ID() || t.approvalID != id || t.answer == nil {
		return false
	}
	t.answer <- allow
	t.answer = nil
	t.approvalID = ""
	return true
}
func emit(w application.Window, event string, data any) {
	w.DispatchWailsEvent(&application.CustomEvent{Name: event, Data: data})
}
func (d *Desktop) progress(s string) {
	d.mu.Lock()
	t := d.task
	d.mu.Unlock()
	if t == nil {
		return
	}

	if t.ai {
		emit(t.window, "ai-event", view{"type": "progress", "text": s})
	} else {
		emit(t.window, "download-progress", s)
	}
}
func (d *Desktop) Chat(ctx context.Context, text string) (view, error) {
	ctx, t, finish, e := d.begin(ctx, true)
	if e != nil {
		return nil, e
	}
	defer finish()
	ctx = ai.WithEvents(ctx, func(data map[string]any) { emit(t.window, "ai-event", data) })
	result, e := d.core.Send(ctx, text, func(wait context.Context, a ai.Approval) <-chan bool {
		id := rand.Text()
		ch := make(chan bool, 1)
		d.mu.Lock()
		t.approvalID = id
		t.answer = ch
		d.mu.Unlock()
		desc := a.Name + " " + string(a.Args)
		if a.Name == "reencode_mp4" {
			desc += " (replaces an MP4 input)"
		}
		risk := "low"
		if a.Risky || a.Foreign {
			risk = "high"
		}
		emit(t.window, "ai-event", view{"type": "confirm_request", "requestId": id, "name": a.Name, "args": a.Args, "risk": risk, "description": desc, "foreign": a.Foreign})
		return ch
	}, func(chunk string) {
		if ctx.Err() == nil {
			emit(t.window, "ai-event", view{"type": "assistant_delta", "text": chunk})
		}
	})
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(e, context.Canceled) {
		return view{"ok": true, "text": ai.StoppedText, "stoppedBecause": "aborted"}, nil
	}
	if e != nil {
		return view{"ok": false, "error": chatFailure(e)}, nil
	}
	return view{"ok": true, "text": result, "stoppedBecause": "done"}, nil
}

func chatFailure(err error) view {
	detail := view{"kind": "error", "message": err.Error()}
	var contextErr *settings.ContextError
	var historyChoice *backend.HistoryChoiceRequired
	var configErr *ai.SettingsError
	var providerErr *ai.ProviderHTTPError
	switch {
	case errors.As(err, &contextErr):
		detail["kind"] = "settings"
		detail["contextField"] = contextErr.Field
	case errors.As(err, &historyChoice), errors.As(err, &configErr):
		detail["kind"] = "settings"
	case errors.As(err, &providerErr):
		detail["kind"] = providerErr.Kind()
	}
	return detail
}

func (d *Desktop) Reset(ctx context.Context) bool {
	if _, e := window(ctx); e != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.task != nil {
		return false
	}
	d.core.Reset()
	return true
}
func (d *Desktop) ChooseFolder(ctx context.Context) (string, error) {
	w, e := window(ctx)
	if e != nil {
		return "", e
	}
	dir, e := chooseDownloadFolder(w)
	if e == nil && dir != "" {
		e = d.core.Preferences.Update(func(p *settings.Preferences) error { p.Folder = dir; return nil })
	}
	return dir, e
}
func (d *Desktop) ClassicSettings() (view, error) {
	p, e := d.core.Preferences.Read()
	if e != nil {
		return nil, e
	}
	return view{"browser": p.Browser, "downloadFolder": p.Folder, "initialDownloadFolder": initialDownloadFolder(p), "subtitlePosition": p.SubtitlePosition, "proxyEnabled": p.ProxyEnabled, "proxyType": p.ProxyType, "proxyAddress": p.ProxyAddress, "uiLanguage": p.Language}, nil
}
func (d *Desktop) SaveClassic(changes map[string]json.RawMessage) (view, error) {
	e := d.core.Preferences.Update(func(p *settings.Preferences) error {
		fields := map[string]any{"browser": &p.Browser, "subtitlePosition": &p.SubtitlePosition, "proxyEnabled": &p.ProxyEnabled, "proxyType": &p.ProxyType, "proxyAddress": &p.ProxyAddress, "uiLanguage": &p.Language}
		for k, v := range changes {
			if k == "downloadFolder" {
				var dir string
				if json.Unmarshal(v, &dir) != nil || dir != p.Folder {
					return errors.New("choose the folder using the native picker")
				}
				continue
			}
			ptr, ok := fields[k]
			if !ok || string(v) == "null" || json.Unmarshal(v, ptr) != nil {
				return errors.New("invalid preference")
			}
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	return d.ClassicSettings()
}
func (d *Desktop) AISettings() (view, error) {
	p, e := d.core.Preferences.Read()
	if e != nil {
		return nil, e
	}
	providers := view{}
	secure := true
	for _, id := range strings.Fields("cohere gemini vertex-ai xai ollama openai-compatible") {
		key, e := d.core.Keys.Lookup(id)
		if e != nil || d.core.Keys.Volatile(id) {
			secure = false
		}
		providers[id] = ai.ProviderView(id, p.Configs[id], key != "")
	}
	return view{"mode": p.Mode, "provider": p.Provider, "confirmMode": p.Confirm, "providers": providers, "keyStorageSecure": secure, "transcriptLimits": p.TranscriptLimits}, nil
}

type ProviderUpdate struct {
	Type string `json:"type"`
	settings.Config
	TranscriptInputChars *int `json:"transcriptInputChars,omitempty"`
}
type AIUpdate struct {
	Mode          string          `json:"mode"`
	Provider      string          `json:"provider"`
	Confirm       string          `json:"confirmMode"`
	Config        *ProviderUpdate `json:"providerConfig"`
	HistoryMode   string          `json:"historyMode"`
	HistoryTarget string          `json:"historyTarget"`
}

func (d *Desktop) SaveAI(change AIUpdate) (view, error) {
	update := func(p *settings.Preferences) error {
		if change.Mode != "" {
			p.Mode = change.Mode
		}
		if change.Provider != "" {
			p.Provider = change.Provider
		}
		if change.Confirm != "" {
			p.Confirm = change.Confirm
		}
		if cfg := change.Config; cfg != nil {
			p.Configs[cfg.Type] = cfg.Config
			if limit := cfg.TranscriptInputChars; limit != nil {
				p.SetTranscriptLimit(ai.TranscriptLimitKey(cfg.Type, cfg.Config), *limit)
			}
		}
		return nil
	}
	var e error
	if change.Provider != "" || change.Config != nil || change.HistoryMode != "" {
		e = d.core.UpdateAI(update, change.HistoryMode, change.HistoryTarget)
	} else {
		e = d.core.Preferences.Update(update)
	}
	if e != nil {
		var choice *backend.HistoryChoiceRequired
		if errors.As(e, &choice) {
			return view{"historyTarget": choice.Target, "historyServer": choice.Server}, nil
		}
		return nil, e
	}
	return d.AISettings()
}
func (d *Desktop) SaveKey(id, key string) (bool, error) { return d.core.Keys.Set(id, key) }
func (d *Desktop) RemoveKey(id string) error            { return d.core.Keys.Remove(id) }

type Connection struct {
	ProviderUpdate
	APIKey string `json:"apiKey"`
}

func (d *Desktop) TestConnection(ctx context.Context, o Connection) (string, error) {
	if o.APIKey == "" && o.Type != "ollama" {
		var e error
		o.APIKey, e = d.core.Keys.Lookup(o.Type)
		if e != nil {
			return "", e
		}
	}
	p, e := ai.NewClient(o.Type, o.Config, o.APIKey)
	if e != nil {
		return "", e
	}
	return p.TestConnection(ctx)
}
func (d *Desktop) OpenExternal(address string) bool {
	u, e := url.Parse(address)
	httpURL := e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
	privacy := runtime.GOOS == "darwin" && address == "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_FilesAndFolders"
	return (httpURL || privacy) && application.Get().Browser.OpenURL(address) == nil
}
