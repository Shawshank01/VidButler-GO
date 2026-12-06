package ai

import (
	"context"
	"strings"
	"testing"
)

type summarizer struct{ calls int }

func (s *summarizer) Chat(_ context.Context, m []Message, tools []Declaration, _ func(string)) (Message, error) {
	s.calls++
	if len(tools) != 0 {
		panic("notes must not execute tools")
	}
	return Message{Text: "[00:00] notes"}, nil
}
func TestNotesReduceToBudget(t *testing.T) {
	p := new(summarizer)
	notes, e := transcriptNotes(t.Context(), p, []rune(strings.Repeat("caption\n", 5000)), 1000)
	if e != nil || len(notes) > 1000 || p.calls < 2 {
		t.Fatal(p.calls, len(notes), e)
	}
}
