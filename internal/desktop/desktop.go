package desktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"

	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/logging"
	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
)

type view = map[string]any

var errOperationBusy = errors.New("another operation is running")

type activeTask struct {
	ctx      context.Context
	window   application.Window
	cancel   context.CancelFunc
	ai       bool
	approval *pendingApproval
}

type pendingApproval struct {
	stop    func() bool
	id      string
	ctx     context.Context
	resolve func(string)
}

type Desktop struct {
	cleanupFolder       string
	cleanupOwner        uint
	offered             map[string]os.FileInfo
	reusedFolder        string
	reusedOwner         uint
	reused              map[string]os.FileInfo
	core                *backend.Backend
	profile             string
	build               BuildInfo
	packaging           packaging
	updates             *appUpdates
	clearUpdateProgress func()
	mu                  sync.Mutex
	profileMu           sync.Mutex
	updateCleanup       sync.Mutex
	task                *activeTask
	queries             map[uint]*activeTask
	clearWebData        bool
}

func window(ctx context.Context) (application.Window, error) {
	w, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || w == nil {
		return nil, errors.New("desktop window required")
	}
	return w, nil
}
func (d *Desktop) begin(ctx context.Context, isAI bool) (context.Context, *activeTask, func(), error) {
	return d.startTask(ctx, isAI, false)
}

func (d *Desktop) startTask(ctx context.Context, isAI, query bool) (context.Context, *activeTask, func(), error) {
	w, e := window(ctx)
	if e != nil {
		return nil, nil, nil, e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.clearWebData || (d.task != nil && !(query && d.task.ai)) ||
		(!isAI && !query && len(d.queries) > 0) || (query && d.queries[w.ID()] != nil) {
		return nil, nil, nil, errOperationBusy
	}
	ctx, cancel := context.WithCancel(ctx)
	t := &activeTask{ctx: ctx, window: w, cancel: cancel, ai: isAI}
	if query {
		if d.queries == nil {
			d.queries = make(map[uint]*activeTask)
		}
		d.queries[w.ID()] = t
	} else {
		d.task = t
	}
	return ctx, t, func() {
		cancel()
		d.mu.Lock()
		defer d.mu.Unlock()
		if query {
			delete(d.queries, w.ID())
		} else if d.task == t {
			d.task = nil
		}
	}, nil
}

func (d *Desktop) cancelWindow(w application.Window) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if w == nil {
		return false
	}
	if d.cleanupOwner == w.ID() {
		d.offered = nil
	}
	if d.reusedOwner == w.ID() {
		d.reused = nil
	}
	query := d.queries[w.ID()]
	if query != nil {
		query.cancel()
	}
	if d.task != nil && d.task.window.ID() == w.ID() {
		d.task.cancel()
		return true
	}
	return query != nil
}

func (d *Desktop) Cancel(ctx context.Context) bool {
	w, err := window(ctx)
	if err != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.task != nil && d.task.window.ID() == w.ID() {
		d.task.cancel()
		return true
	}
	if query := d.queries[w.ID()]; query != nil {
		query.cancel()
		return true
	}
	return false
}

func (d *Desktop) CancelClassicQuery(ctx context.Context) bool {
	w, err := window(ctx)
	if err != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if query := d.queries[w.ID()]; query != nil {
		query.cancel()
		return true
	}
	return false
}

func (d *Desktop) takeApproval(w application.Window, id string) *pendingApproval {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range []*activeTask{d.task, d.queries[w.ID()]} {
		if t != nil && t.window.ID() == w.ID() && t.approval != nil && t.approval.id == id {
			approval := t.approval
			t.approval = nil
			approval.stop()
			return approval
		}
	}
	return nil
}

func (d *Desktop) Confirm(ctx context.Context, id string, allow bool) bool {
	choice := "cancel"
	if allow {
		choice = "allow"
	}
	return d.ConfirmChoice(ctx, id, choice)
}

func (d *Desktop) ConfirmChoice(ctx context.Context, id, choice string) bool {
	w, e := window(ctx)
	if e != nil {
		return false
	}
	approval := d.takeApproval(w, id)
	if approval == nil || approval.ctx.Err() != nil {
		return false
	}
	approval.resolve(choice)
	return true
}

func (d *Desktop) registerApproval(wait context.Context, t *activeTask, resolve func(string), emitConfirm func(string)) error {
	approval := &pendingApproval{id: rand.Text(), ctx: wait, resolve: resolve}
	d.mu.Lock()
	if wait.Err() != nil {
		d.mu.Unlock()
		return wait.Err()
	}
	t.approval = approval
	approval.stop = context.AfterFunc(wait, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if t.approval == approval {
			t.approval = nil
		}
	})
	d.mu.Unlock()
	emitConfirm(approval.id)
	return nil
}

func (d *Desktop) requestApproval(wait context.Context, t *activeTask, a ai.Approval) <-chan bool {
	desc := a.Name + " " + string(a.Args)
	if a.Name == "reencode_mp4" {
		desc += " (replaces an MP4 input)"
	}
	risk := "low"
	if a.Risky || a.Foreign {
		risk = "high"
	}
	answer := make(chan bool, 1)
	err := d.registerApproval(wait, t, func(choice string) {
		answer <- choice == "allow"
	}, func(id string) {
		emit(t.window, "ai-event", view{"type": "confirm_request", "requestId": id, "name": a.Name, "args": a.Args, "risk": risk, "description": desc, "foreign": a.Foreign})
	})
	if err != nil {
		return nil
	}
	return answer
}

func (d *Desktop) confirmClassicChoice(ctx context.Context, owner *activeTask, payload view) (string, error) {
	answer := make(chan string, 1)
	err := d.registerApproval(ctx, owner, func(choice string) {
		answer <- choice
	}, func(id string) {
		data := view{"requestId": id}
		for k, v := range payload {
			data[k] = v
		}
		emit(owner.window, "classic-confirm", data)
	})
	if err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case choice := <-answer:
		return choice, ctx.Err()
	}
}

func (d *Desktop) confirmClassicReplace(ctx context.Context, owner *activeTask, kind, file string) (bool, error) {
	choice, err := d.confirmClassicChoice(ctx, owner, view{"kind": kind, "file": file})
	if err != nil {
		return false, err
	}
	return choice == "allow", nil
}

func (d *Desktop) confirmClassicPlaylist(ctx context.Context, owner *activeTask, prompt media.PlaylistPrompt) (media.PlaylistChoice, error) {
	choice, err := d.confirmClassicChoice(ctx, owner, view{
		"kind":       "playlist",
		"action":     prompt.Action,
		"count":      prompt.Count,
		"knownTotal": prompt.KnownTotal,
		"title":      prompt.Title,
	})
	if err != nil {
		return media.PlaylistCancel, err
	}
	switch media.PlaylistChoice(choice) {
	case media.PlaylistAll, media.PlaylistFirst:
		return media.PlaylistChoice(choice), nil
	default:
		return media.PlaylistCancel, nil
	}
}

func emit(w application.Window, event string, data any) {
	w.DispatchWailsEvent(&application.CustomEvent{Name: event, Data: data})
}
func (d *Desktop) progress(s string) {
	d.mu.Lock()
	t := d.task
	d.mu.Unlock()
	if t == nil || t.ctx.Err() != nil {
		return
	}

	if t.ai {
		emit(t.window, "ai-event", view{"type": "progress", "text": s})
	} else {
		emit(t.window, "download-progress", s)
	}
}
func (d *Desktop) Chat(ctx context.Context, text string) (ChatResult, error) {
	ctx, t, finish, e := d.begin(ctx, true)
	if e != nil {
		if errors.Is(e, errOperationBusy) {
			return ChatResult{Error: chatFailure(e)}, nil
		}
		return ChatResult{}, e
	}
	defer finish()
	ctx = ai.WithEvents(ctx, func(data map[string]any) { emit(t.window, "ai-event", data) })
	ctx = ai.WithPlaylistConfirm(ctx, func(prompt media.PlaylistPrompt) (media.PlaylistChoice, error) {
		return d.confirmClassicPlaylist(ctx, t, prompt)
	})
	result, e := d.core.Send(ctx, text, func(wait context.Context, a ai.Approval) <-chan bool {
		return d.requestApproval(wait, t, a)
	}, func(chunk string) {
		if ctx.Err() == nil {
			emit(t.window, "ai-event", view{"type": "assistant_delta", "text": chunk})
		}
	})
	if e != nil {
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(e, context.Canceled) {
			result.Text, result.StoppedBecause = ai.StoppedText, "aborted"
		} else {
			return ChatResult{Error: chatFailure(e)}, nil
		}
	}
	return ChatResult{OK: true, Text: result.Text, StoppedBecause: result.StoppedBecause, Steps: result.Steps}, nil
}

func chatFailure(err error) *ChatError {
	detail := &ChatError{Kind: ai.FailureKind(err), Message: err.Error()}
	var contextErr *settings.ContextError
	var historyChoice *backend.HistoryChoiceRequired
	switch {
	case errors.Is(err, errOperationBusy):
		detail.Kind = "busy"
		detail.Message = "Another operation is running. Wait for it to finish and try again."
	case errors.As(err, &contextErr):
		detail.Kind = "settings"
		detail.ContextField = contextErr.Field
	case errors.As(err, &historyChoice):
		detail.Kind = "settings"
	case errors.Is(err, context.DeadlineExceeded):
		detail.Message = "The provider did not respond in time. Try again."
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

func (d *Desktop) changeProfile(change func() error) error {
	d.profileMu.Lock()
	defer d.profileMu.Unlock()
	d.mu.Lock()
	deleted := d.clearWebData
	d.mu.Unlock()
	if deleted {
		return settings.ErrDeleted
	}
	return change()
}

func (d *Desktop) ChooseFolder(ctx context.Context) (string, error) {
	w, e := window(ctx)
	if e != nil {
		return "", e
	}
	dir, e := d.chooseDownloadFolder(w)
	if e == nil && dir != "" {
		e = d.changeProfile(func() error {
			return d.core.Preferences.Update(func(p *settings.Preferences) error { p.Folder = dir; return nil })
		})
	}
	return dir, e
}
func (d *Desktop) ClassicSettings() (ClassicPreferences, error) {
	p, e := d.core.Preferences.Read()
	if e != nil {
		return ClassicPreferences{}, e
	}
	return ClassicPreferences{
		Browser: p.Browser, DownloadFolder: p.Folder, InitialDownloadFolder: initialDownloadFolder(p),
		SubtitlePosition: p.SubtitlePosition, ProxyEnabled: p.ProxyEnabled, ProxyType: p.ProxyType, ProxyAddress: p.ProxyAddress,
		UILanguage: p.Language, SystemLanguage: systemLanguage(),
	}, nil
}
func (d *Desktop) SaveClassic(changes map[string]json.RawMessage) (ClassicPreferences, error) {
	e := d.changeProfile(func() error {
		return d.core.Preferences.Update(func(p *settings.Preferences) error {
			if raw, supplied := changes["downloadFolder"]; supplied {
				var folder *string
				if json.Unmarshal(raw, &folder) != nil || folder == nil || *folder != p.Folder {
					return errors.New("choose the folder using the native picker")
				}
			}
			p.ApplyClassic(changes)
			return nil
		})
	})
	if e != nil {
		return ClassicPreferences{}, e
	}
	return d.ClassicSettings()
}
func (d *Desktop) AISettings() (AISettingsSnapshot, error) {
	p, e := d.core.Preferences.Read()
	if e != nil {
		return AISettingsSnapshot{}, e
	}
	providers := map[string]ai.ProviderSnapshot{}
	secure := true
	for _, id := range strings.Fields("cohere gemini vertex-ai xai ollama openai-compatible") {
		hasKey, keySecure := d.core.Keys.Status(id)
		secure = secure && keySecure
		providers[id] = ai.ProviderView(id, p.Configs[id], hasKey)
	}
	return AISettingsSnapshot{
		Mode: p.Mode, Provider: p.Provider, ConfirmMode: p.Confirm, Providers: providers,
		KeyStorageSecure: secure, TranscriptLimits: p.TranscriptLimits,
	}, nil
}

type ProviderUpdate struct {
	Type                 string  `json:"type"`
	Model                *string `json:"model,omitempty"`
	BaseURL              *string `json:"baseUrl,omitempty"`
	Thinking             *string `json:"thinkingLevel,omitempty"`
	Reasoning            *string `json:"reasoningEffort,omitempty"`
	TranscriptInputChars *int    `json:"transcriptInputChars,omitempty"`
}

func (update ProviderUpdate) merge(config settings.Config) settings.Config {
	for target, value := range map[*string]*string{
		&config.Model: update.Model, &config.BaseURL: update.BaseURL,
		&config.Thinking: update.Thinking, &config.Reasoning: update.Reasoning,
	} {
		if value != nil {
			*target = strings.TrimSpace(*value)
		}
	}
	if update.Type == "gemini" {
		config.BaseURL = ""
	}
	return config
}

type AIUpdate struct {
	Mode          string          `json:"mode"`
	Provider      string          `json:"provider"`
	Confirm       string          `json:"confirmMode"`
	Config        *ProviderUpdate `json:"providerConfig"`
	HistoryMode   string          `json:"historyMode"`
	HistoryTarget string          `json:"historyTarget"`
}

func (d *Desktop) SaveAI(change AIUpdate) (AISettingsSnapshot, error) {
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
			merged := cfg.merge(p.Configs[cfg.Type])
			p.Configs[cfg.Type] = merged
			if limit := cfg.TranscriptInputChars; limit != nil {
				p.SetTranscriptLimit(ai.TranscriptLimitKey(cfg.Type, merged), *limit)
			}
		}
		return nil
	}
	e := d.changeProfile(func() error {
		if change.Provider != "" || change.Config != nil || change.HistoryMode != "" {
			return d.core.UpdateAI(update, change.HistoryMode, change.HistoryTarget)
		}
		return d.core.Preferences.Update(update)
	})
	if e != nil {
		var choice *backend.HistoryChoiceRequired
		if errors.As(e, &choice) {
			return AISettingsSnapshot{HistoryTarget: choice.Target, HistoryServer: choice.Server}, nil
		}
		return AISettingsSnapshot{}, e
	}
	return d.AISettings()
}
func (d *Desktop) SaveKey(id, key string) (bool, error) {
	var persisted bool
	err := d.changeProfile(func() error {
		var err error
		persisted, err = d.core.Keys.Set(id, key)
		return err
	})
	return persisted, err
}

func (d *Desktop) RemoveKey(id string) error {
	return d.changeProfile(func() error { return d.core.Keys.Remove(id) })
}

type Connection struct {
	ProviderUpdate
	APIKey string `json:"apiKey"`
}

func (d *Desktop) TestConnection(ctx context.Context, o Connection) (string, error) {
	o.APIKey = strings.TrimSpace(o.APIKey)
	if o.APIKey == "" && o.Type != "ollama" {
		var e error
		o.APIKey, e = d.core.Keys.Lookup(o.Type)
		if e != nil {
			return "", e
		}
	}
	saved, e := d.core.Preferences.Read()
	if e != nil {
		return "", e
	}
	p, e := ai.NewClient(o.Type, o.merge(saved.Configs[o.Type]), o.APIKey)
	if e != nil {
		return "", e
	}
	secrets := append(d.core.Keys.Secrets(), o.APIKey)
	message, e := p.TestConnection(ctx)
	if e != nil {
		return "", errors.New(logging.RedactSecrets(e.Error(), secrets...))
	}
	return logging.RedactSecrets(message, secrets...), nil
}
func (d *Desktop) OpenExternal(address string) bool {
	address = strings.TrimSpace(address)
	u, e := url.Parse(address)
	httpURL := e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
	privacy := runtime.GOOS == "darwin" && (address == "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_FilesAndFolders" ||
		address == "x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders")
	return (httpURL || privacy) && application.Get().Browser.OpenURL(address) == nil
}
