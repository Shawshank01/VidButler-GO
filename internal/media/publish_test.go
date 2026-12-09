package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishRejectsEmptyOutput(t *testing.T) {
	folder := t.TempDir()
	dir := filepath.Join(folder, ".vidbutler-stage")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "empty.mp4"
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := publish(t.Context(), root, dir, name); !errors.Is(err, errNoOutput) {
		t.Fatalf("expected no output error, got %v", err)
	}
	if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty output reached the destination: %v", err)
	}
}

func TestPublishBatchRejectsEmptyOutput(t *testing.T) {
	for _, mode := range []string{"new", "refresh", "pinned", "reuse"} {
		t.Run(mode, func(t *testing.T) {
			folder := t.TempDir()
			const name = "empty.mp4"
			dest := filepath.Join(folder, name)
			original := "existing MP4"
			if mode == "reuse" {
				original = ""
			}
			var pinned os.FileInfo
			var refresh func(string) bool
			var reused *[]string
			if mode != "new" {
				if err := os.WriteFile(dest, []byte(original), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "refresh":
				refresh = func(file string) bool { return file == name }
			case "pinned":
				var err error
				pinned, err = os.Stat(dest)
				if err != nil {
					t.Fatal(err)
				}
			case "reuse":
				reused = new([]string)
			}
			var runner Runner
			saved, err := runner.stageDownload(t.Context(), Context{Folder: folder}, func(dir string) error {
				if err := os.WriteFile(filepath.Join(dir, "a-valid.mp4"), []byte("valid output"), 0600); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(dir, name), nil, 0600)
			}, &pinned, refresh, reused)
			if !errors.Is(err, errNoOutput) || len(saved) != 0 {
				t.Fatalf("expected batch rejection, got %v, %v", saved, err)
			}
			if _, err := os.Stat(filepath.Join(folder, "a-valid.mp4")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the other output reached the destination: %v", err)
			}
			got, err := os.ReadFile(dest)
			if mode == "new" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("empty output reached the destination: %v", err)
				}
			} else if err != nil || string(got) != original {
				t.Fatalf("existing output changed: %q, %v", got, err)
			}
		})
	}
}
