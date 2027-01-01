package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Bookmark is a named SQL query.
type Bookmark struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
}

// ErrBookmarkExists is returned by AddBookmark when the name is in use.
var ErrBookmarkExists = errors.New("a bookmark with this name already exists")

// bookmarksFile is the on-disk layout of bookmarks.json.
type bookmarksFile struct {
	Bookmarks []Bookmark `json:"bookmarks"`
}

// BookmarksPath returns the default location, ~/.pgview/bookmarks.json.
func BookmarksPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pgview", "bookmarks.json"), nil
}

// LoadBookmarks reads all bookmarks from path. A missing file is an empty list.
func LoadBookmarks(path string) ([]Bookmark, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file bookmarksFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return file.Bookmarks, nil
}

// AddBookmark saves b. If the name is in use, it replaces that bookmark or,
// without replace, returns ErrBookmarkExists.
func AddBookmark(path string, b Bookmark, replace bool) error {
	b.Name = strings.TrimSpace(b.Name)
	b.SQL = strings.TrimSpace(b.SQL)
	switch {
	case b.Name == "":
		return errors.New("name is required")
	case strings.ContainsFunc(b.Name, unicode.IsControl):
		return errors.New("name must not contain control characters")
	case b.SQL == "":
		return errors.New("the query is empty")
	}
	// Read the file again, to keep what another pgview process has added.
	all, err := LoadBookmarks(path)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(x Bookmark) bool { return x.Name == b.Name })
	switch {
	case i < 0:
		all = append(all, b)
	case replace:
		all[i] = b
	default:
		return ErrBookmarkExists
	}
	return writeJSON(path, bookmarksFile{Bookmarks: all})
}

// DeleteBookmark removes the bookmark called name.
func DeleteBookmark(path, name string) error {
	all, err := LoadBookmarks(path)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(x Bookmark) bool { return x.Name == name })
	if i < 0 {
		return fmt.Errorf("no bookmark named %q", name)
	}
	return writeJSON(path, bookmarksFile{Bookmarks: slices.Delete(all, i, i+1)})
}
