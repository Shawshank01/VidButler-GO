package ai

import "context"

type eventKey struct{}

func WithEvents(ctx context.Context, emit func(map[string]any)) context.Context {
	return context.WithValue(ctx, eventKey{}, emit)
}
func event(ctx context.Context, data map[string]any) {
	if sink, ok := ctx.Value(eventKey{}).(func(map[string]any)); ok && ctx.Err() == nil {
		sink(data)
	}
}
