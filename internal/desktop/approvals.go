package desktop

import (
	"context"
	"crypto/rand"

	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type pendingApproval struct {
	stop    func() bool
	id      string
	ctx     context.Context
	resolve func(string)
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
