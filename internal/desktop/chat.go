package desktop

import (
	"context"
	"errors"

	"github.com/Shawshank01/VidButler-GO/internal/ai"
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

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
