//go:build unix

package tui

import (
	"syscall"
	"testing"
)

// A closed terminal or kill must end pgview like q does, so that the audit files
// are finished.
func TestSignalsStop(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		setTestHome(t, t.TempDir())
		app := newApp(nil, "test", Config{}, false)
		ui := startUI(t, app)
		ignore := app.stopOnSignals()
		if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		ui.waitStopped()
		ignore()
	}
}
