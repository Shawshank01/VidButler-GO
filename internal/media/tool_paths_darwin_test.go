package media

import (
	"slices"
	"testing"
)

func TestMacPackageManagerPathOrder(t *testing.T) {
	for _, tt := range []struct {
		name, arch string
		translated bool
		want       []string
	}{
		{"Intel", "amd64", false, []string{"/opt/local/bin", "/usr/local/bin", "/opt/homebrew/bin"}},
		{"Apple Silicon", "arm64", false, []string{"/opt/homebrew/bin", "/opt/local/bin", "/usr/local/bin"}},
		{"Rosetta", "amd64", true, []string{"/opt/homebrew/bin", "/opt/local/bin", "/usr/local/bin"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths := macPackageManagerPaths(tt.arch, tt.translated)
			last := -1
			for _, dir := range tt.want {
				index := slices.Index(paths, dir)
				if index <= last {
					t.Fatalf("want %v in order, got %v", tt.want, paths)
				}
				last = index
			}
		})
	}
}
