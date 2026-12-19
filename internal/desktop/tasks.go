package desktop

import (
	"context"
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var errOperationBusy = errors.New("another operation is running")

type activeTask struct {
	ctx      context.Context
	window   application.Window
	cancel   context.CancelFunc
	ai       bool
	approval *pendingApproval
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
