package media

import "fmt"

// ValidationError carries a message that can be shown without exposing process or filesystem errors.
type ValidationError string

func (e ValidationError) Error() string { return string(e) }

func ValidateURL(value string) error {
	switch {
	case value == "" || len(value) > 2048:
		return ValidationError(`"url" must be between 1 and 2048 characters.`)
	case !validURL(value):
		return ValidationError(`"url" must be a valid HTTP or HTTPS URL without whitespace or control characters.`)
	}
	return nil
}

func ValidateFileHint(value string) error {
	if len(value) == 0 || len(value) > 255 {
		return ValidationError(`"file" must be between 1 and 255 characters.`)
	}
	if !validName(value) {
		return ValidationError(`"file" must be a file name from list_downloads, not a path.`)
	}
	return nil
}

func ValidateTimestamp(value, name string) error {
	if _, err := seconds(value); err != nil {
		return ValidationError(fmt.Sprintf("%q must be a non-negative timestamp in seconds, M:SS or H:MM:SS, optionally with up to three decimal places.", name))
	}
	return nil
}
