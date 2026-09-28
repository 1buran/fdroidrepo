package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// listing is the F-Droid listing layout under
// fastlane/metadata/android/<locale>: the texts and the screenshots the client
// shows. Every file is optional; a missing one simply leaves the field empty.
type listing struct {
	name        string
	summary     string
	description string
	whatsNew    string
	screenshots []string
}

// readListing reads the listing of one release from a listing directory with
// one subdirectory per locale. The changelog file is named after the
// versionCode, so a new release needs a new file.
func readListing(listingDir, locale string, versionCode int64) (*listing, error) {
	dir := filepath.Join(listingDir, locale)
	name, err := readOptionalFile(filepath.Join(dir, "title.txt"))
	if err != nil {
		return nil, err
	}
	summary, err := readOptionalFile(filepath.Join(dir, "short_description.txt"))
	if err != nil {
		return nil, err
	}
	description, err := readOptionalFile(filepath.Join(dir, "full_description.txt"))
	if err != nil {
		return nil, err
	}
	whatsNew, err := readOptionalFile(filepath.Join(dir, "changelogs", fmt.Sprintf("%d.txt", versionCode)))
	if err != nil {
		return nil, err
	}
	shots, err := filepath.Glob(filepath.Join(dir, "images", "phoneScreenshots", "*.png"))
	if err != nil {
		return nil, fmt.Errorf("failed to list the screenshots of %s: %w", locale, err)
	}
	slices.Sort(shots)
	return &listing{
		name:        name,
		summary:     summary,
		description: description,
		whatsNew:    whatsNew,
		screenshots: shots,
	}, nil
}

// readOptionalFile returns the trimmed content of a file, or an empty string
// when the file does not exist.
func readOptionalFile(path string) (string, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the path is built from the repository layout and the project root
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to read %s: %w", path, err)
	}
	return strings.TrimSpace(string(raw)), nil
}
