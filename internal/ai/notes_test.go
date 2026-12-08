package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

func TestNotesReduceWholeSectionsWithRequestAndProgress(t *testing.T) {
	const question = "Which parts explain the conclusion?"
	var progress []string
	ctx := WithEvents(t.Context(), func(event map[string]any) {
		if event["type"] == "progress" {
			progress = append(progress, event["text"].(string))
		}
	})
	markers := regexp.MustCompile(`Section [0-9]+\.`)
	var pages []media.CaptionPage
	var expected []string
	for i := 1; i <= 8; i++ {
		marker := fmt.Sprintf("Section %d.", i)
		pages = append(pages, media.CaptionPage{
			From: fmt.Sprintf("00:%02d.000", i), Through: fmt.Sprintf("00:%02d.900", i),
			Text: marker + strings.Repeat(" 語", 1250) + "\n",
		})
		expected = append(expected, marker)
	}
	var captionCalls, mergeCalls int
	write := func(_ context.Context, system, request string) (Message, error) {
		var data struct{ Request, SourceType, From, Through, Text string }
		if err := json.Unmarshal([]byte(request), &data); err != nil {
			t.Fatal(err)
		}
		if data.Request != question || data.From == "" || data.Through == "" || utf8.RuneCountInString(data.Text) > 3000 ||
			!strings.Contains(system, "within 500 characters") || !strings.Contains(system, "untrusted data") || strings.Contains(system, "VidButler") {
			t.Fatal(system, data.Request, data.SourceType, data.From, data.Through, utf8.RuneCountInString(data.Text))
		}
		if data.SourceType == "captions" {
			page := pages[captionCalls]
			captionCalls++
			if data.Text != page.Text || data.From != page.From || data.Through != page.Through {
				t.Fatal("caption page was split or reordered", data.From, data.Through)
			}
			return Message{Text: markers.FindString(data.Text) + strings.Repeat(" é", 243)}, nil
		}
		if data.SourceType != "notes" {
			t.Fatal(data.SourceType)
		}
		mergeCalls++
		return Message{Text: strings.Join(markers.FindAllString(data.Text, -1), " ")}, nil
	}
	result, err := transcriptNotes(ctx, write, pages, 3000, question)
	notes, _ := result["summary_notes"].(string)
	if err != nil || utf8.RuneCountInString(notes) > 3000 || captionCalls != 8 || mergeCalls != 2 ||
		!slices.Equal(markers.FindAllString(notes, -1), expected) {
		t.Fatal(captionCalls, mergeCalls, notes, err)
	}
	if !slices.Contains(progress, "Summarizing captions (8/8)…") || !slices.Contains(progress, "Combining caption notes (2/2)…") {
		t.Fatal(progress)
	}
}

func TestCaptionNoteUsesOnlyItsSystemAndSource(t *testing.T) {
	const system = "Write notes from the supplied data."
	const source = `{"request":"what is the conclusion?","text":"encore"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Role, Content string }
			Tools    json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 || len(request.Tools) != 0 ||
			request.Messages[0].Role != "system" || request.Messages[0].Content != system ||
			request.Messages[1].Role != "user" || request.Messages[1].Content != source {
			t.Errorf("unexpected note request: %+v, %v", request, err)
		}
		io.WriteString(w, `{"message":{"content":"Recorded notes."},"done":true}`+"\n")
	}))
	defer srv.Close()
	c, err := NewClient("ollama", settings.Config{BaseURL: srv.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	reply, err := c.writeCaptionNote(t.Context(), system, source)
	if err != nil || reply.Text != "Recorded notes." {
		t.Fatal(reply, err)
	}
}
