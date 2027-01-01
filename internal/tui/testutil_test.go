package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// setTestHome points os.UserHomeDir at dir on every development platform:
// Unix reads $HOME, Windows (including Go run from Cygwin or Git Bash) reads
// %USERPROFILE%. Without both, tests on Windows would touch the real home.
func setTestHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// testUI runs an App on a simulated terminal.
type testUI struct {
	t      *testing.T
	app    *App
	screen tcell.SimulationScreen
	done   chan struct{} // closed when the application has stopped
}

func startUI(t *testing.T, app *App) *testUI {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	ui := &testUI{t: t, app: app, screen: screen, done: make(chan struct{})}
	app.tv.SetScreen(screen)
	go func() {
		defer close(ui.done)
		if err := app.tv.Run(); err != nil {
			t.Errorf("TUI error: %v", err)
		}
	}()
	t.Cleanup(func() {
		app.tv.Stop()
		ui.waitStopped()
		app.shutdown()
	})
	ui.waitFor("view") // logo: first frame drawn
	// Run re-initialises the screen to 80x25, so enlarge it afterwards.
	app.tv.QueueUpdateDraw(func() { screen.SetSize(200, 40) })
	return ui
}

func (ui *testUI) key(k tcell.Key) {
	ui.app.tv.QueueEvent(tcell.NewEventKey(k, 0, tcell.ModNone))
}

func (ui *testUI) typeText(s string) {
	for _, r := range s {
		ui.app.tv.QueueEvent(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
}

// text returns what is on the screen, read on the UI goroutine.
func (ui *testUI) text() string {
	var b strings.Builder
	ui.app.tv.QueueUpdate(func() {
		cells, width, _ := ui.screen.GetContents()
		for i, c := range cells {
			if i > 0 && i%width == 0 {
				b.WriteByte('\n')
			}
			b.WriteString(string(c.Runes))
		}
	})
	return b.String()
}

func (ui *testUI) waitUntil(what string, ok func(screen string) bool) {
	ui.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		screen := ui.text()
		if ok(screen) {
			return
		}
		if time.Now().After(deadline) {
			ui.t.Fatalf("timed out waiting for %s; screen:\n%s", what, screen)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (ui *testUI) waitFor(want string) {
	ui.t.Helper()
	ui.waitUntil(want, func(s string) bool { return strings.Contains(s, want) })
}

func (ui *testUI) waitGone(unwanted string) {
	ui.t.Helper()
	ui.waitUntil("no "+unwanted, func(s string) bool { return !strings.Contains(s, unwanted) })
}

// idle waits until no operation runs in the background.
func (ui *testUI) idle() {
	ui.t.Helper()
	ui.waitUntil("the operation", func(string) bool {
		busy := false
		ui.app.tv.QueueUpdate(func() { busy = ui.app.op != nil })
		return !busy
	})
}

// do runs f on the UI goroutine and waits for the operation that it starts.
func (ui *testUI) do(f func()) {
	ui.t.Helper()
	ui.app.tv.QueueUpdateDraw(f)
	ui.idle()
}

func (ui *testUI) waitStopped() {
	ui.t.Helper()
	select {
	case <-ui.done:
	case <-time.After(10 * time.Second):
		ui.t.Error("application did not stop")
	}
}

// Ctrl with a letter is not that letter, and Enter, Tab, and Backspace are none.
func TestTyped(t *testing.T) {
	for _, k := range []tcell.Key{tcell.KeyCtrlN, tcell.KeyCtrlE, tcell.KeyEnter, tcell.KeyTab, tcell.KeyBackspace, tcell.KeyDown} {
		if r := typed(tcell.NewEventKey(k, 0, tcell.ModNone)); r != 0 {
			t.Errorf("key %v typed %q", k, r)
		}
	}
	if r := typed(tcell.NewEventKey(tcell.KeyRune, 'n', tcell.ModNone)); r != 'n' {
		t.Errorf("typed %q, want n", r)
	}
}
