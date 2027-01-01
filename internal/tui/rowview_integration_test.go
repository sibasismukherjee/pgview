//go:build integration

package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// openRow shows the first row of a table in the row editor and selects the
// field with the given index.
func openRow(app *App, ui *testUI, table string, field int) {
	ui.t.Helper()
	app.tv.QueueUpdateDraw(func() {
		app.pages.RemovePage(pageRowView)
		app.curTable = "pgview_restoretest." + table
		app.resetGrid()
		app.showData()
	})
	pressF(ui, field)
}

func pressF(ui *testUI, field int) {
	ui.t.Helper()
	ui.typeText("f")
	ui.waitFor("Row Viewer")
	for range field {
		ui.key(tcell.KeyDown)
	}
}

func TestRowEditor(t *testing.T) {
	app := auditedApp(t)
	for _, sql := range []string{
		`CREATE TABLE keys (a numeric(10,2), b timestamptz, c uuid, d date, e bool, f float8, g text, v text, PRIMARY KEY (a, b, c, d, e, f, g))`,
		`INSERT INTO keys SELECT 1.50, '2026-01-02 03:04:05.678901+02', 'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11', '2026-02-03', e, 0.1, 'NULL', 'old' FROM (VALUES (true), (false)) x(e)`,
	} {
		if _, err := app.client.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	noKey, lineItems, orders := dump(t, app, "nokey"), dump(t, app, `"Line Items"`), dump(t, app, "orders")

	ui := startUI(t, app)
	edit := func(suffix string) {
		ui.typeText("e")
		ui.typeText(suffix)
		ui.key(tcell.KeyEnter)
		ui.waitFor("(edited)")
		ui.key(tcell.KeyCtrlS)
	}

	// Only the selected row changes, with and without audit mode.
	for _, audited := range []bool{true, false} {
		app.tv.QueueUpdate(func() { app.auditMode = audited })
		openRow(app, ui, "Line Items", 2)
		edit("9")
		ui.waitFor("● UPDATE")
		ui.waitGone("(edited)")
		app.tv.QueueUpdate(func() {
			got := dump(t, app, `"Line Items"`)
			before, after := strings.Split(lineItems, "\n"), strings.Split(got, "\n")
			changed := 0
			for i := range before {
				if after[i] != before[i] {
					changed++
				}
			}
			if changed != 1 {
				t.Errorf("audit %v: %d rows changed, want 1:\n%s", audited, changed, got)
			}
			lineItems = got
		})

		// The row is gone by the time it is saved.
		openRow(app, ui, "orders", 1)
		app.tv.QueueUpdate(func() { _, _ = app.client.Exec("DELETE FROM orders") })
		edit("x")
		ui.waitFor("Not saved: rolled back, it would change 0 rows instead of 1")
		app.tv.QueueUpdate(func() {
			_, _ = app.client.Exec("INSERT INTO orders VALUES (1, 'an order')")
			if got := dump(t, app, "orders"); got != orders {
				t.Errorf("orders = %s", got)
			}
		})
	}

	openRow(app, ui, "keys", 7)
	edit("er")
	ui.waitGone("(edited)")
	app.tv.QueueUpdate(func() {
		if got := dump(t, app, "keys"); strings.Count(got, "older") != 1 {
			t.Errorf("keys, want one changed row:\n%s\n%s", got, app.footer.GetText(true))
		}
	})

	openRow(app, ui, "nokey", 0)
	ui.typeText("e")
	ui.waitFor("nokey has no primary key")

	// A SQL result does not belong to the table opened last.
	app.tv.QueueUpdateDraw(func() {
		app.pages.RemovePage(pageRowView)
		app.doRunSQL("SELECT 1 AS id, 'other' AS label")
	})
	ui.waitFor("SQL Result")
	pressF(ui, 1)
	ui.waitFor("SQL result")
	ui.waitFor("label")
	ui.typeText("e")
	ui.waitFor("SQL results are read-only")
	app.tv.QueueUpdate(func() {
		if got := dump(t, app, "nokey"); got != noKey {
			t.Errorf("nokey = %s", got)
		}
	})
}
