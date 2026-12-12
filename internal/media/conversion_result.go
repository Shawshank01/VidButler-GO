package media

import (
	"context"
	"slices"
)

// ConversionResult describes files using names relative to the selected download folder.
type ConversionResult struct {
	File      string   `json:"file"`
	Files     []string `json:"files"`
	Message   string   `json:"message"`
	Temporary []string `json:"temporary_files"`
	Existing  []string `json:"existing_files"`
}

func (r *Runner) HardsubConversion(ctx context.Context, c Context, link, lang, codec, position string) (ConversionResult, error) {
	var output string
	files, err := r.hardsubTrack(ctx, c, link, lang, codec, position, &output)
	if err != nil {
		return ConversionResult{}, err
	}
	return hardsubConversionResult(output, files), nil
}

func hardsubConversionResult(output string, files ClassicFiles) ConversionResult {
	result := ConversionResult{
		File: output, Files: []string{output}, Message: "Hardsub completed. Saved as: " + output,
		Temporary: []string{}, Existing: []string{},
	}
	for _, name := range files.Existing {
		if name != output && !slices.Contains(result.Existing, name) {
			result.Existing = append(result.Existing, name)
		}
	}
	for _, name := range files.Files {
		if name != output && !slices.Contains(result.Existing, name) && !slices.Contains(result.Temporary, name) {
			result.Temporary = append(result.Temporary, name)
		}
	}
	return result
}

func (r *Runner) ReencodeConversion(ctx context.Context, c Context, name string) (ConversionResult, error) {
	output, cover, err := r.reencode(ctx, c, name, false, nil)
	if err != nil {
		return ConversionResult{}, err
	}
	leftovers := []string{}
	if output != name {
		leftovers = append(leftovers, name)
	}
	if cover != nil {
		leftovers = append(leftovers, cover.Name())
	}
	// Retained inputs are reported as leftovers and marked pre-existing to exclude them from default cleanup.
	return ConversionResult{
		File: output, Files: []string{output}, Message: "Re-encoding completed. Saved as: " + output,
		Temporary: leftovers, Existing: slices.Clone(leftovers),
	}, nil
}
