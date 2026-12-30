package tui

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/sibasismukherjee/pgview/internal/config"
)

// startPicker opens pgview without a connection, with conns already saved.
func startPicker(t *testing.T, conns ...config.Connection) (ui *testUI, path string) {
	t.Helper()
	home := t.TempDir()
	setTestHome(t, home)
	path = filepath.Join(home, ".pgview", "connections.json")
	for _, c := range conns {
		if err := config.AddConnection(path, c); err != nil {
			t.Fatal(err)
		}
	}
	ui = startUI(t, newApp(nil, "test", Config{}, false))
	ui.waitFor("Connections")
	return ui, path
}

func loadSaved(t *testing.T, path string) []config.Connection {
	t.Helper()
	conns, err := config.LoadConnections(path)
	if err != nil {
		t.Fatal(err)
	}
	return conns
}

func TestPicker_StartupEmptyAndEscQuits(t *testing.T) {
	ui, _ := startPicker(t)
	ui.waitFor("no saved connections")
	ui.waitFor("not connected")
	ui.key(tcell.KeyEnter) // nothing to connect to
	ui.key(tcell.KeyEscape)
	ui.waitStopped()
}

func TestPicker_AddEditDelete(t *testing.T) {
	ui, path := startPicker(t)

	// Add: name, host, keep port and database, user, then save.
	ui.typeText("a")
	ui.waitFor("Add connection")
	ui.typeText("local")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("host is required") // form stays open
	ui.key(tcell.KeyTab)
	ui.typeText("localhost")
	for range 3 {
		ui.key(tcell.KeyTab)
	}
	ui.typeText("alice")
	ui.key(tcell.KeyCtrlS)
	ui.waitGone("Add connection")
	ui.waitFor("localhost")
	want := config.Connection{Name: "local", Host: "localhost", Port: 5432, DBName: "postgres", User: "alice", SSLMode: "prefer"}
	if got := loadSaved(t, path); len(got) != 1 || got[0] != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}

	// Edit: change the name; an invalid port is rejected first.
	ui.typeText("e")
	ui.waitFor("Edit connection")
	ui.typeText("-dev")
	ui.key(tcell.KeyTab)
	ui.key(tcell.KeyTab)
	ui.typeText("x")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("is not a number")
	ui.key(tcell.KeyBackspace2)
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("local-dev")
	want.Name = "local-dev"
	ui.waitGone("Edit connection")
	if got := loadSaved(t, path); len(got) != 1 || got[0] != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}

	// Delete needs an explicit y.
	ui.typeText("d")
	ui.waitFor("delete connection")
	ui.key(tcell.KeyEnter)
	ui.waitGone("delete connection")
	if len(loadSaved(t, path)) != 1 {
		t.Fatal("deleted without confirmation")
	}
	ui.typeText("d")
	ui.waitFor("delete connection")
	ui.typeText("y")
	ui.key(tcell.KeyEnter)
	ui.waitFor("no saved connections")
	if got := loadSaved(t, path); len(got) != 0 {
		t.Errorf("still saved: %+v", got)
	}
}

func TestPicker_FormEscDiscards(t *testing.T) {
	ui, path := startPicker(t)
	ui.typeText("a")
	ui.waitFor("Add connection")
	ui.typeText("draft")
	ui.key(tcell.KeyEscape)
	ui.waitFor("no saved connections")
	if got := loadSaved(t, path); len(got) != 0 {
		t.Errorf("saved %+v", got)
	}
}

// [prod] would vanish if it were parsed as a tview colour tag.
func TestPicker_ShowsBracketedNames(t *testing.T) {
	ui, _ := startPicker(t, config.Connection{Name: "[prod]", Host: "h", User: "u"})
	ui.waitFor("[prod]")
	ui.typeText("d")
	ui.waitFor(`delete connection "[prod]"?`)
}

func TestPicker_MalformedFile(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	path := filepath.Join(home, ".pgview", "connections.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	ui := startUI(t, newApp(nil, "test", Config{}, false))
	ui.waitFor("invalid character")
}

func TestPicker_PasswordIsMaskedAndNotSaved(t *testing.T) {
	// A listener that is closed right away yields a port that refuses connections.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	ui, path := startPicker(t, config.Connection{Name: "down", Host: "127.0.0.1", Port: port, User: "alice", SSLMode: "disable"})
	ui.key(tcell.KeyEnter)
	ui.waitFor("password for alice@127.0.0.1")
	ui.typeText("hunter2")
	ui.waitFor("*******")
	if strings.Contains(ui.text(), "hunter2") {
		t.Error("password is visible")
	}
	ui.key(tcell.KeyEnter)
	ui.waitFor("failed to connect")
	if strings.Contains(ui.text(), "hunter2") {
		t.Error("password leaked into the error message")
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "hunter2") {
		t.Error("password was saved")
	}

	// The shared input bar must not stay masked.
	ui.typeText("d")
	ui.waitFor("delete connection")
	ui.typeText("visible")
	ui.waitFor("visible")
}

func TestPicker_EscCancelsConnecting(t *testing.T) {
	// Accepts connections but never answers, like a stalled server.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	ui, _ := startPicker(t, config.Connection{
		Name: "stalled", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "u", SSLMode: "disable",
	})
	ui.key(tcell.KeyEnter)
	ui.waitFor("password for")
	ui.key(tcell.KeyEnter)
	ui.waitFor("Connecting to stalled")
	ui.typeText("a") // ignored while connecting
	ui.key(tcell.KeyEscape)
	ui.waitFor("Connection attempt cancelled")
	ui.waitFor("not connected")
}

func TestPicker_QueryTimeout(t *testing.T) {
	ui, path := startPicker(t, config.Connection{Name: "prod", Host: "h", User: "u"})
	ui.waitFor("default")
	ui.typeText("e")
	ui.waitFor("Edit connection")
	for range 6 {
		ui.key(tcell.KeyTab)
	}
	ui.typeText("10x")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("is not a duration")
	ui.key(tcell.KeyBackspace2)
	ui.typeText("s")
	ui.key(tcell.KeyCtrlS)
	ui.waitGone("Edit connection")
	ui.waitFor("10s")
	if got := loadSaved(t, path)[0].QueryTimeout; got != "10s" {
		t.Errorf("QueryTimeout = %q, want 10s", got)
	}
}
