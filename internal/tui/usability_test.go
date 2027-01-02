package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/sibasismukherjee/pgview/internal/config"
	"github.com/sibasismukherjee/pgview/internal/db"
)

func TestShorten(t *testing.T) {
	for _, tc := range []struct {
		in    string
		width int
		want  string
	}{
		{"short", 5, "short"},
		{"db.example.com:5432", 11, "db.ex…:5432"},
		{"äöüäöü", 5, "äö…öü"},
	} {
		if got := shorten(tc.in, tc.width); got != tc.want {
			t.Errorf("shorten(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
		}
	}
}

func TestOneLine(t *testing.T) {
	if got := oneLine("a\r\nb\nc\rd"); got != "a↵b↵c↵d" {
		t.Errorf("got %q", got)
	}
}

// Every view has its keys in the help, and its own come first.
func TestHelpText(t *testing.T) {
	for _, s := range helpSections {
		if s.page == "" {
			continue
		}
		if text := helpText(s.page); !strings.HasPrefix(strings.TrimLeft(text, "\n "), "[#569cd6::b]"+s.title) {
			t.Errorf("help of %s starts with %.60q", s.page, text)
		}
	}
}

// openTestPage shows a page without a database.
func openTestPage(t *testing.T, sql string) (*App, *testUI) {
	t.Helper()
	app := newApp(nil, "test", Config{}, false)
	ui := startUI(t, app)
	app.tv.QueueUpdateDraw(func() { app.openSQL(sql) })
	ui.waitFor("SQL Editor")
	return app, ui
}

// Text that has not run comes back, and Ctrl+Z undoes replacing it.
func TestEditorKeepsText(t *testing.T) {
	setTestHome(t, t.TempDir())
	app, ui := openTestPage(t, "SELECT 'given'")
	reopen := func() {
		t.Helper()
		ui.key(tcell.KeyEscape)
		ui.waitGone("SQL Editor")
		app.tv.QueueUpdateDraw(func() { app.openSQL("SELECT 'given'") })
		ui.waitFor("SQL Editor")
	}
	reopen() // without a change, there is nothing to keep
	ui.waitFor("SELECT 'given'")
	ui.waitGone("has not run yet")

	ui.key(tcell.KeyCtrlL)
	ui.waitGone("SELECT 'given'")
	ui.typeText("SELECT 'typed'")
	ui.waitFor("SELECT 'typed'")
	for range 2 {
		reopen()
		ui.waitFor("SELECT 'typed'")
		ui.waitFor("has not run yet")
	}

	ui.key(tcell.KeyCtrlT)
	ui.waitFor("<↵> load")
	ui.key(tcell.KeyDown)
	ui.key(tcell.KeyEnter)
	ui.waitGone("SELECT 'typed'")
	ui.key(tcell.KeyCtrlZ)
	ui.waitFor("SELECT 'typed'")

	ui.key(tcell.KeyCtrlL)
	reopen()
	ui.waitFor("SELECT 'given'")
}

func TestHelpScreen(t *testing.T) {
	setTestHome(t, t.TempDir())
	app := newApp(nil, "test", Config{}, false)
	ui := startUI(t, app)
	ui.waitFor("no saved connections")
	ui.typeText("?")
	ui.waitFor("switch the connection")
	ui.key(tcell.KeyEscape)
	ui.waitFor("no saved connections")
	ui.typeText("a") // the keys work again
	ui.waitFor("Add connection")
}

// The first Esc after an error only removes the message.
func TestPicker_EscAfterFailure(t *testing.T) {
	ui, _ := startPicker(t, config.Connection{Name: "down", Host: "127.0.0.1", Port: 1, User: "u", DBName: "d", SSLMode: "disable"})
	ui.key(tcell.KeyEnter)
	ui.waitFor("password for")
	ui.key(tcell.KeyEnter)
	ui.waitFor("127.0.0.1:1")
	ui.key(tcell.KeyEscape)
	ui.waitGone("127.0.0.1:1")
	select {
	case <-ui.done:
		t.Fatal("pgview has quit")
	case <-time.After(100 * time.Millisecond):
	}
	ui.key(tcell.KeyEscape)
	ui.waitStopped()
}

func TestHeaderShowsHost(t *testing.T) {
	setTestHome(t, t.TempDir())
	app := newApp(nil, "test", Config{}, false)
	ui := startUI(t, app)
	app.tv.QueueUpdateDraw(func() {
		ui.screen.SetSize(120, 30)
		app.dbUser, app.dbName, app.dbHost = "postgres", "inventory", "orders-db.prod.example.com:5432"
		app.client = &db.Client{} // never used
		app.setConnPanel()
	})
	defer app.tv.QueueUpdate(func() { app.client = nil })
	ui.waitFor("postgres@inventory")
	ui.waitFor("orders-db….com:5432")
}

func TestWriteProtected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookmarks.json")
	if err := config.AddBookmark(path, config.Bookmark{Name: "a", SQL: "SELECT 1"}, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(path, 0o600) }() // for the cleanup on Windows
	err := config.AddBookmark(path, config.Bookmark{Name: "b", SQL: "SELECT 2"}, false)
	if err == nil || !strings.Contains(err.Error(), "write-protected") {
		t.Errorf("err = %v", err)
	}
	if got, err := config.LoadBookmarks(path); err != nil || len(got) != 1 {
		t.Errorf("bookmarks = %v, %v", got, err)
	}
}
