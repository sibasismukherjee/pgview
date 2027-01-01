//go:build integration

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// gridApp shows a table with known rows in the data view.
func gridApp(t *testing.T) (*App, *testUI) {
	t.Helper()
	setTestHome(t, t.TempDir())
	app := auditedApp(t)
	for _, sql := range []string{
		`CREATE TABLE grid (id int PRIMARY KEY, "Status" text, amount numeric, info jsonb, tags text[])`,
		`INSERT INTO grid VALUES (1, 'open', 30, '["x"]', '{a,b}'), (2, 'closed', 10, '{"k": 1}', NULL),
			(3, 'open', 20, NULL, '{b}'), (4, NULL, 9, NULL, '{}')`,
	} {
		if _, err := app.client.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	ui := startUI(t, app)
	app.tv.QueueUpdateDraw(func() {
		app.curTable = "pgview_restoretest.grid"
		app.resetGrid()
		app.showData()
	})
	ui.waitFor("closed")
	return app, ui
}

// ids waits until the first column shows these ids.
func (ui *testUI) ids(want string) {
	ui.t.Helper()
	got := ""
	ui.waitUntil("ids "+want, func(string) bool {
		ui.app.tv.QueueUpdate(func() {
			var ids []string
			for row := 1; row < ui.app.dataWidget.GetRowCount(); row++ {
				ids = append(ids, ui.app.dataGridCellValue(row, 0))
			}
			got = strings.Join(ids, "")
		})
		return got == want
	})
}

func TestGridSort(t *testing.T) {
	app, ui := gridApp(t)
	ui.key(tcell.KeyRight)
	ui.key(tcell.KeyRight)
	ui.typeText("s")
	ui.ids("4231") // numeric, not text order
	ui.waitFor("amount ↑1")
	ui.waitFor("Sorted by: amount ASC")
	ui.typeText("s")
	ui.ids("1324")
	ui.waitFor("amount ↓1")

	ui.key(tcell.KeyLeft)
	ui.typeText("s") // replaces the order
	ui.waitFor("Sorted by: Status ASC")
	ui.key(tcell.KeyRight)
	ui.typeText("SS")
	ui.ids("2134")
	ui.waitFor("Status ↑1")
	ui.waitFor("amount ↓2")
	ui.waitFor("Sorted by: Status ASC, amount DESC")
	app.tv.QueueUpdate(func() {
		if want := `ORDER BY "Status" ASC, "amount" DESC, "id"`; !strings.HasSuffix(app.exportSQL, want) {
			t.Errorf("export does not keep the order: %s", app.exportSQL)
		}
	})

	// The row viewer knows the plain column name, and keeps the order.
	ui.typeText("f")
	ui.waitFor("Row")
	ui.key(tcell.KeyEscape)
	ui.waitFor("Sorted by")
	ui.typeText("e")
	ui.waitFor("<Ctrl+X>")
	ui.key(tcell.KeyEscape)
	ui.waitFor("Sorted by")

	ui.typeText("c")
	ui.waitGone("Sorted by")
	ui.ids("1234")

	// The order belongs to the table.
	ui.typeText("s")
	ui.waitFor("Sorted by")
	ui.key(tcell.KeyEscape)
	ui.waitFor("Schema")
	app.tv.QueueUpdate(func() {
		if len(app.grid.sorts) != 0 || app.dataCol != 0 {
			t.Errorf("left over: %+v, column %d", app.grid, app.dataCol)
		}
	})
}

func TestGridFilterBar(t *testing.T) {
	app, ui := gridApp(t)
	ui.key(tcell.KeyRight)
	ui.typeText("Fopen")
	ui.waitFor("filter  Status  =  open")
	ui.key(tcell.KeyEnter)
	ui.ids("13")
	ui.waitFor("[Status = 'open']")

	// Another column, chosen in the bar, is AND-ed.
	ui.typeText("F25")
	ui.key(tcell.KeyTab)
	ui.key(tcell.KeyRight) // amount
	ui.key(tcell.KeyTab)
	for range 3 {
		ui.key(tcell.KeyDown) // >
	}
	ui.waitFor("filter  amount  >  25")
	ui.key(tcell.KeyEnter)
	ui.ids("1")
	ui.waitFor("[Status = 'open'] [amount > '25']")

	// And so is the "/" filter; clearing that keeps the chips.
	ui.typeText("/id=3")
	ui.key(tcell.KeyEnter)
	ui.waitFor("(no rows)")
	ui.typeText("/")
	ui.key(tcell.KeyEscape)
	ui.ids("1")

	ui.typeText("c")
	ui.ids("1234")
	ui.waitGone("[Status")

	// Esc changes nothing.
	ui.typeText("Fzzz")
	ui.key(tcell.KeyEscape)
	ui.waitGone("zzz")
	ui.ids("1234")

	// IS NULL takes no value.
	ui.typeText("F")
	ui.key(tcell.KeyUp)
	ui.key(tcell.KeyUp)
	ui.waitFor("IS NULL  (no value)")
	ui.key(tcell.KeyEnter)
	ui.ids("4")
	ui.typeText("c")
	ui.ids("1234")

	// A value of the wrong type is reported and not applied.
	ui.key(tcell.KeyRight)
	ui.typeText("Fabc")
	ui.key(tcell.KeyEnter)
	ui.waitFor("invalid input syntax for type numeric")
	ui.ids("1234")
	app.tv.QueueUpdate(func() {
		if len(app.grid.filters) != 0 {
			t.Errorf("filters = %v", app.grid.filters)
		}
	})
}

func TestGridFilterTypes(t *testing.T) {
	app, ui := gridApp(t)
	for _, tc := range []struct {
		col, op, val, want string
	}{
		{"info", "=", "x", "1"},
		{"info", "=", `{"k": 1}`, "2"},
		{"info", opLike, `"k"`, "2"},
		{"tags", "=", "b", "13"},
		{"tags", "!=", "a", "234"},
		{"tags", opLike, "A", "1"},
		{"Status", opLike, "OPE", "13"},
		{"Status", "!=", "open", "24"},
		{"Status", opIsNotNull, "", "123"},
		{"amount", "<=", "10", "24"},
		{"amount", "=", "30.0", "1"},
	} {
		app.tv.QueueUpdateDraw(func() {
			f := columnFilter{col: tc.col, op: tc.op, val: tc.val}
			for _, c := range app.tableColumns {
				if c.Name == tc.col {
					f.oid = c.OID
				}
			}
			app.changeGrid(func(g *gridState) { *g = gridState{filters: []columnFilter{f}, sorts: []columnSort{{col: "id"}}} })
		})
		ui.ids(tc.want)
	}
}

func TestGridColumnCursor(t *testing.T) {
	app, ui := gridApp(t)
	column := func(want int) {
		t.Helper()
		ui.waitUntil("column", func(string) bool {
			got := 0
			app.tv.QueueUpdate(func() { got = app.dataCol })
			return got == want
		})
	}
	ui.key(tcell.KeyLeft)
	column(0)
	for range 9 {
		ui.key(tcell.KeyRight)
	}
	column(4)
	ui.key(tcell.KeyDown) // moving between rows keeps the column
	ui.typeText("Gg")
	column(4)
	ui.typeText(":") // wait until all keys are handled
	ui.waitFor(" : connect")
	ui.key(tcell.KeyEscape)
	ui.waitGone(" : connect")

	// Every column of a wide result can be brought on screen.
	app.tv.QueueUpdateDraw(func() {
		cols := make([]string, 40)
		for i := range cols {
			cols[i] = "'" + strings.Repeat("v", 12) + "' AS col" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		}
		app.doRunSQL("SELECT " + strings.Join(cols, ", "))
	})
	ui.waitFor("SQL Result")
	column(0)
	for range 39 {
		ui.key(tcell.KeyRight)
	}
	ui.waitFor("colnb")
	for range 39 {
		ui.key(tcell.KeyLeft)
	}
	ui.waitFor("colaa")

	ui.typeText("s")
	ui.waitFor("SQL results cannot be filtered or sorted")

	// A click on a header selects the column, one beside the cells nothing.
	app.tv.QueueUpdateDraw(func() { app.showData() })
	ui.waitFor("Status")
	click := func(x, y int) {
		for _, b := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
			app.tv.QueueEvent(tcell.NewEventMouse(x, y, b, tcell.ModNone))
		}
	}
	x, y := 0, 0
	app.tv.QueueUpdate(func() { x, y, _ = app.dataWidget.GetCell(0, 2).GetLastPosition() })
	click(x+1, y)
	column(2)
	click(x+1, y+20)
	ui.typeText("s")
	ui.waitFor("Sorted by: amount ASC")
}

func openEditor(app *App, ui *testUI, sql string) {
	app.tv.QueueUpdateDraw(func() { app.openSQL(sql) })
	ui.waitFor("<Ctrl+X>")
}

func TestPlanView(t *testing.T) {
	app, ui := gridApp(t)
	before := dump(t, app, "grid")
	unchanged := func() {
		t.Helper()
		app.tv.QueueUpdate(func() {
			if got := dump(t, app, "grid"); got != before {
				t.Errorf("the table changed:\n%s", got)
			}
			if app.client.InTransaction() {
				t.Error("a transaction is still open")
			}
		})
	}

	openEditor(app, ui, "SELECT * FROM grid WHERE id = 1")
	ui.key(tcell.KeyCtrlX)
	ui.waitFor("the query has not run")
	ui.waitFor("(cost=")
	ui.typeText("a")
	ui.waitFor("the query has run")
	ui.waitFor("actual time=")
	ui.key(tcell.KeyEscape)
	ui.waitFor("<Ctrl+X>")
	ui.waitFor("WHERE id = 1")

	// Writes are planned but never run.
	for _, sql := range []string{"DELETE FROM grid", "WITH d AS (DELETE FROM grid RETURNING *) SELECT * FROM d"} {
		openEditor(app, ui, sql)
		ui.key(tcell.KeyCtrlX)
		ui.waitFor("Delete on grid")
		ui.typeText("a")
		ui.waitFor("this one changes the database")
		ui.waitFor("the query has not run")
		unchanged()
		ui.key(tcell.KeyEscape)
		ui.waitFor("<Ctrl+X>")
	}
	for _, sql := range []string{"ANALYZE DELETE FROM grid", "(ANALYZE) DELETE FROM grid", "ANALYZE VERBOSE DELETE FROM grid"} {
		openEditor(app, ui, sql)
		ui.key(tcell.KeyCtrlX)
		ui.waitFor("syntax error")
		unchanged()
		ui.key(tcell.KeyEscape)
		ui.waitFor("<Ctrl+X>")
	}

	// A function that writes is stopped by the read-only transaction.
	app.tv.QueueUpdate(func() {
		if _, err := app.client.Exec(`CREATE FUNCTION wipe() RETURNS int LANGUAGE sql AS 'DELETE FROM grid; SELECT 1'`); err != nil {
			t.Error(err)
		}
	})
	openEditor(app, ui, "SELECT wipe()")
	ui.key(tcell.KeyCtrlX)
	ui.waitFor("the query has not run")
	ui.typeText("a")
	ui.waitFor("read-only transaction")
	unchanged()
	ui.key(tcell.KeyEscape)
	ui.waitFor("<Ctrl+X>")

	// The user's own transaction is left alone.
	app.tv.QueueUpdate(func() { _, _ = app.client.Exec("BEGIN") })
	openEditor(app, ui, "SELECT 1")
	ui.key(tcell.KeyCtrlX)
	ui.waitFor("the query has not run")
	ui.typeText("a")
	ui.waitFor("finish the open transaction first")
	app.tv.QueueUpdate(func() {
		if !app.client.InTransaction() {
			t.Error("the transaction was ended")
		}
		_, _ = app.client.Exec("ROLLBACK")
	})
}

func TestBookmarkKeys(t *testing.T) {
	app, ui := gridApp(t)
	home, _ := os.UserHomeDir()
	file := filepath.Join(home, ".pgview", "bookmarks.json")
	saved := func() string {
		data, _ := os.ReadFile(file)
		return string(data)
	}

	openEditor(app, ui, "")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("the editor is empty")
	ui.key(tcell.KeyCtrlP)
	ui.waitFor("No bookmarks yet")

	save := func(sql, name string) {
		openEditor(app, ui, sql)
		ui.key(tcell.KeyCtrlS)
		ui.waitFor("bookmark name")
		ui.typeText(name)
		ui.key(tcell.KeyEnter)
	}
	save("SELECT 'first'", "open orders")
	ui.waitFor(`Saved bookmark "open orders"`)
	save("SELECT 'second'", "users")
	ui.waitFor(`Saved bookmark "users"`)

	// Replacing asks first.
	save("SELECT 'third'", "users")
	ui.waitFor(`replace bookmark "users"?`)
	ui.typeText("n")
	ui.key(tcell.KeyEnter)
	ui.waitGone("replace bookmark")
	if !strings.Contains(saved(), "second") {
		t.Errorf("replaced without consent: %s", saved())
	}
	ui.typeText("-- typed") // the editor has the focus again
	ui.waitFor("-- typed")
	save("SELECT 'third'", "users")
	ui.waitFor(`replace bookmark "users"?`)
	ui.typeText("y")
	ui.key(tcell.KeyEnter)
	ui.waitFor(`Saved bookmark "users"`)

	// Load by searching.
	openEditor(app, ui, "")
	ui.key(tcell.KeyCtrlP)
	ui.waitFor("SELECT 'first'")
	ui.typeText("usr")
	ui.waitGone("open orders")
	ui.key(tcell.KeyEnter)
	ui.waitFor("<Ctrl+X>")
	ui.waitFor("SELECT 'third'")
	ui.key(tcell.KeyCtrlE)
	ui.waitFor("SQL Result")

	// Delete asks as well.
	openEditor(app, ui, "")
	ui.key(tcell.KeyCtrlP)
	ui.waitFor("open orders")
	ui.key(tcell.KeyCtrlD)
	ui.waitFor(`delete bookmark "open orders"?`)
	ui.key(tcell.KeyEscape)
	ui.waitGone("delete bookmark")
	ui.key(tcell.KeyCtrlD)
	ui.typeText("y")
	ui.key(tcell.KeyEnter)
	ui.waitGone("open orders")
	ui.key(tcell.KeyEscape)
	ui.waitFor("<Ctrl+X>")
	if got := saved(); strings.Contains(got, "first") || !strings.Contains(got, "third") {
		t.Errorf("bookmarks.json = %s", got)
	}
}
