package ai

import (
	"encoding/json"
	"github.com/Shawshank01/VidButler-GO/internal/media"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"testing"
)

func TestToolBoundary(t *testing.T) {
	tools := testMediaTools(&media.Runner{}, media.Context{})
	names := map[string]bool{}
	for _, tool := range tools {
		if names[tool.Name] {
			t.Fatal("duplicate tool")
		}
		names[tool.Name] = true
		for _, args := range []string{`{"raw_flags":["--help"]}`, `{"downloadFolder":"/tmp"}`, `{"url":"https://example.test","Folder":"/tmp"}`} {
			if _, e := tool.Prepare(json.RawMessage(args)); e == nil {
				t.Fatal(tool.Name, args)
			}
		}
	}
	if len(names) != 17 || !names["translate_subtitles"] || !names["download_with_translated_hardsub"] {
		t.Fatal(names)
	}
}
func TestLockedOrigins(t *testing.T) {
	for _, id := range []string{"cohere", "xai", "vertex-ai"} {
		if _, e := NewClient(id, settings.Config{BaseURL: "https://other.invalid"}, "secret"); e == nil {
			t.Fatal(id)
		}
	}
	if !foreign([]Message{{Role: "tool", Text: "https://other.invalid/"}}, "https://other.invalid/") {
		t.Fatal("trusted tool-supplied URL")
	}
}
