package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBookmarks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "bookmarks.json")
	check := func(want ...Bookmark) {
		t.Helper()
		got, err := LoadBookmarks(path)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %v, %v; want %v", got, err, want)
		}
	}
	check()

	a, b := Bookmark{"late orders", "SELECT 'é\n' <> '[red]'"}, Bookmark{"b", "SELECT 2"}
	for _, x := range []Bookmark{{" late orders ", a.SQL + "\n"}, b} {
		if err := AddBookmark(path, x, false); err != nil {
			t.Fatal(err)
		}
	}
	check(a, b)

	a2 := Bookmark{a.Name, "SELECT 3"}
	if err := AddBookmark(path, a2, false); !errors.Is(err, ErrBookmarkExists) {
		t.Errorf("duplicate name: %v", err)
	}
	check(a, b)
	if err := AddBookmark(path, a2, true); err != nil {
		t.Fatal(err)
	}
	check(a2, b)

	for _, bad := range []Bookmark{{" ", "SELECT 1"}, {"x\ny", "SELECT 1"}, {"x", " \n"}} {
		if AddBookmark(path, bad, true) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if DeleteBookmark(path, "missing") == nil {
		t.Error("deleting a missing bookmark must fail")
	}
	if err := DeleteBookmark(path, a.Name); err != nil {
		t.Fatal(err)
	}
	check(b)
}

// A file that cannot be read must not be replaced.
func TestBookmarks_BrokenFileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookmarks.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if AddBookmark(path, Bookmark{"a", "SELECT 1"}, true) == nil || DeleteBookmark(path, "a") == nil {
		t.Error("want errors")
	}
	if data, _ := os.ReadFile(path); string(data) != "{broken" {
		t.Errorf("file changed to %q", data)
	}
}
