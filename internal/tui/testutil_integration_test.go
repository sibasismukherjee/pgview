//go:build integration

package tui

// doRunSQL runs a query without asking and shows the result.
func (app *App) doRunSQL(query string) { app.runSQL(query, false, false) }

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
