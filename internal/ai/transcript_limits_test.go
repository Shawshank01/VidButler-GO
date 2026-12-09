package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

func TestTranscriptBudgetUsesLoadedOllamaModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/ps" {
			t.Error(r.Method, r.URL.Path)
		}
		io.WriteString(w, `{"models":[{"name":"unrelated","context_length":250000},{"name":"fixture:latest","context_length":16384}]}`)
	}))
	defer server.Close()
	for _, tc := range []struct {
		model string
		want  int
	}{
		{"fixture", 2*(16384-2048) - len("A question")},
		{"missing", 3000},
	} {
		client, err := NewClient("ollama", settings.Config{BaseURL: server.URL, Model: tc.model}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := client.transcriptBudget(t.Context(), "A question"); got != tc.want {
			t.Fatal(tc.model, got, tc.want)
		}
	}
}

func TestTranscriptOverridesAreSavedByServerAndModel(t *testing.T) {
	store := settings.New(t.TempDir())
	const provider = "openai-compatible"
	first := settings.Config{BaseURL: "https://EXAMPLE.test:443/v1/", Model: "large"}
	wantKey := TranscriptLimitKey(provider, first)
	if err := store.Update(func(p *settings.Preferences) error {
		p.SetTranscriptLimit(wantKey, 24000)
		p.SetTranscriptLimit(TranscriptLimitKey(provider, settings.Config{BaseURL: first.BaseURL, Model: "small"}), 2000)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err := store.Read()
	if err != nil || len(p.TranscriptLimits) != 2 || p.TranscriptLimits[TranscriptLimitKey(provider, settings.Config{BaseURL: "https://example.test/v1", Model: "large"})] != 24000 ||
		p.TranscriptLimits[TranscriptLimitKey(provider, settings.Config{BaseURL: "https://other.test/v1", Model: "large"})] != 0 {
		t.Fatal(p.TranscriptLimits, err)
	}
	if err := store.Update(func(p *settings.Preferences) error {
		p.SetTranscriptLimit(wantKey, 999)
		return nil
	}); err == nil {
		t.Fatal("invalid limit accepted")
	}
	if err := store.Update(func(p *settings.Preferences) error {
		p.SetTranscriptLimit(wantKey, 0)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err = store.Read()
	if err != nil || len(p.TranscriptLimits) != 1 || p.TranscriptLimits[wantKey] != 0 {
		t.Fatal(p.TranscriptLimits, err)
	}
}

func TestFixedProviderTranscriptLimitKeysMatchElectron(t *testing.T) {
	for _, tc := range []struct{ provider, settingsBase, requestURL string }{
		{"gemini", "", "https://generativelanguage.googleapis.com/v1beta/interactions"},
		{"cohere", "https://api.cohere.com/v2", "https://api.cohere.com/v2/chat"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			cfg := settings.Config{Model: "fixture"}
			if key := TranscriptLimitKey(tc.provider, cfg); key != tc.provider+"\n"+tc.settingsBase+"\nfixture" {
				t.Fatalf("unexpected transcript limit key %q", key)
			}
			view := ProviderView(tc.provider, cfg, true)
			if view["baseUrl"] != tc.settingsBase || view["defaultBaseUrl"] != tc.settingsBase {
				t.Fatalf("unexpected provider settings addresses %q, %q", view["baseUrl"], view["defaultBaseUrl"])
			}
			client, err := NewClient(tc.provider, cfg, "fixture-key")
			if err != nil {
				t.Fatal(err)
			}
			if client.endpoint != tc.requestURL {
				t.Fatalf("unexpected provider request URL %q", client.endpoint)
			}
		})
	}
}

func TestTranscriptSummaryRebatchesFromSelectedPage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses an executable shell fixture")
	}
	bin := t.TempDir()
	var vtt strings.Builder
	vtt.WriteString("WEBVTT\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&vtt, "\n00:%02d.000 --> 00:%02d.900\nCue %d %s\n", i, i, i, strings.Repeat("x", 650))
	}
	script := `#!/bin/sh
case " $* " in
  *' --dump-json '*) printf '%s\n' '{"subtitles":{"en":[{"name":"English"}]}}'; exit ;;
esac
cat > caption.en.vtt <<'EOF'
` + vtt.String() + "EOF\n"
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var rejected, notes int
	minFrom := "00:04.000"
	write := func(_ context.Context, _, request string) (Message, error) {
		var part struct{ Text, From string }
		if err := json.Unmarshal([]byte(request), &part); err != nil {
			return Message{}, err
		}
		if part.From < minFrom || (minFrom == "00:04.000" && strings.Contains(part.Text, "Cue 3 ")) {
			t.Fatal("retried from an earlier page", part.From)
		}
		if len(part.Text) > 1200 {
			rejected++
			return Message{}, &ProviderHTTPError{Status: 400, contextLimit: true}
		}
		notes++
		return Message{Text: part.From}, nil
	}
	for _, tool := range mediaTools(&media.Runner{ToolsDir: bin}, media.Context{}, write, nil, 2400, "Summarize") {
		if tool.Name != "get_video_transcript" {
			continue
		}
		run := func(args string) summarizedResult {
			t.Helper()
			action, err := tool.Prepare(json.RawMessage(args))
			if err != nil {
				t.Fatal(err)
			}
			result, err := action.Run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			return result.(summarizedResult)
		}
		const pageTwo = `{"url":"https://example.test/video","page":2}`
		result := run(pageTwo)
		if rejected != 1 || notes != 5 {
			t.Fatal(rejected, notes, result)
		}
		run(pageTwo)
		if rejected != 1 || notes != 5 {
			t.Fatal("repeated summary triggered more provider calls", rejected, notes)
		}
		minFrom = "00:01.000"
		run(`{"url":"https://example.test/video","page":1}`)
		if rejected != 1 || notes <= 5 {
			t.Fatal("summary of a different page did not reuse the smaller batch size", rejected, notes)
		}
		priorNotes := notes
		run(pageTwo)
		if rejected != 1 || notes != priorNotes {
			t.Fatal("summary was evicted after visiting another page", rejected, notes)
		}
		raw := run(`{"url":"https://example.test/video","mode":"page","page":2}`)
		page := raw.data.(fields)
		if page["total_pages"] != 3 || !strings.Contains(page["transcript"].(string), "Cue 4 ") {
			t.Fatal("page numbering changed after reducing the summary batch size", raw)
		}
		return
	}
	t.Fatal("transcript tool missing")
}
