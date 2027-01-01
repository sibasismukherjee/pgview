//go:build integration

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestCancelQuery(t *testing.T) {
	app, ui := gridApp(t)
	started := time.Now()
	app.tv.QueueUpdateDraw(func() { app.doRunSQL("SELECT pg_sleep(60)") })
	ui.waitFor("Esc cancels")
	ui.typeText("qe:") // ignored
	ui.key(tcell.KeyCtrlN)
	app.tv.QueueEvent(tcell.NewEventMouse(3, 12, tcell.Button1, tcell.ModNone))
	ui.key(tcell.KeyEscape)
	ui.waitFor("Cancelled")
	ui.idle()
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("cancelling took %v", took)
	}
	ui.waitFor("closed") // the table is still there
	ui.do(func() { app.doRunSQL("SELECT 'usable' AS state") })
	ui.waitFor("usable")

	// Stopping pgview does not wait for the query.
	app.tv.QueueUpdateDraw(func() { app.doRunSQL("SELECT pg_sleep(60)") })
	ui.waitFor("Esc cancels")
	started = time.Now()
	app.tv.Stop()
	ui.waitStopped()
	app.shutdown()
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("stopping took %v", took)
	}
}

// The statistics of the list and the first page use the same connection.
func TestStatsWhileOpening(t *testing.T) {
	app, ui := gridApp(t)
	for range 15 {
		ui.do(app.showTableList)
		ui.typeText("jjjk") // each step asks for statistics
		ui.key(tcell.KeyEnter)
		ui.waitUntil("the data view", func(string) bool {
			front := ""
			app.tv.QueueUpdate(func() { front, _ = app.pages.GetFrontPage() })
			return front == pageData
		})
		app.tv.QueueUpdate(func() {
			if front, _ := app.pages.GetFrontPage(); front != pageData || app.tableInfo == nil {
				t.Errorf("page %s: %s", front, app.dataWidget.GetCell(0, 0).Text)
			}
		})
	}
	ui.do(app.showTableList)
	ui.typeText("j")
	ui.waitFor("indexes")
}

func TestPagingIsComplete(t *testing.T) {
	app, ui := gridApp(t)
	ui.exec(
		"CREATE TABLE many (id int PRIMARY KEY, same text)", "INSERT INTO many SELECT g, 'x' FROM generate_series(1, 450) g",
		"CREATE TABLE many_nokey AS SELECT * FROM many",
		"CREATE VIEW many_view AS SELECT * FROM many",
	)
	for _, tc := range []struct {
		table, col string
		unstable   bool
	}{{"many", "same", false}, {"many", "", false}, {"many_nokey", "same", false}, {"many_nokey", "", true}, {"many_view", "same", true}} {
		ui.do(func() {
			app.curTable = "pgview_restoretest." + tc.table
			app.resetGrid()
			if tc.col != "" {
				app.grid.sorts = []columnSort{{col: tc.col}}
			}
			app.showData()
		})
		seen := map[string]bool{}
		for page := range 3 {
			if page > 0 {
				ui.typeText("n")
				ui.waitFor(fmt.Sprintf("offset %d", page*dataPageSize))
				ui.idle()
			}
			app.tv.QueueUpdate(func() {
				for row := 1; row < app.dataWidget.GetRowCount(); row++ {
					seen[app.dataGridCellValue(row, 0)] = true
				}
			})
			// Rows move when they are updated, which changes the order on disk.
			ui.exec("UPDATE " + strings.TrimSuffix(tc.table, "_view") + " SET same = 'x' WHERE id = 1")
		}
		if !tc.unstable && tc.table == "many" && len(seen) != 450 {
			t.Errorf("%+v: saw %d of 450 rows", tc, len(seen))
		}
		if got := strings.Contains(ui.text(), "No primary key: rows can repeat"); got != tc.unstable {
			t.Errorf("%+v: notice shown: %v", tc, got)
		}
	}
}

func TestSQLResultKeys(t *testing.T) {
	app, ui := gridApp(t)
	ui.exec("CREATE SEQUENCE runs")
	app.dmlConfirmThreshold = 50
	ui.do(func() { app.doRunSQL("SELECT 'run ' || nextval('runs') AS v") })
	ui.waitFor("run 1")
	for _, key := range []string{"n", "p"} {
		ui.typeText(key)
		ui.waitFor("SQL results have no pages")
		ui.waitFor("run 1")
	}
	ui.typeText("/")
	ui.waitFor("SQL results cannot be filtered")
	ui.typeText("r")
	ui.waitFor("run 2")

	// Exporting writes the rows on the screen and does not run the SQL again.
	file := filepath.Join(t.TempDir(), "out.csv")
	ui.do(func() { app.confirmExport("csv", file) })
	ui.waitFor("Exported 1 rows")
	if data, _ := os.ReadFile(file); string(data) != "v\nrun 2\n" {
		t.Errorf("export = %q", data)
	}

	// Repeating a write always asks, whatever its size.
	app.tv.QueueUpdate(func() { app.dmlConfirmThreshold = 0 })
	ui.do(func() {
		app.executeWithGuards("INSERT INTO grid (id) VALUES ((SELECT max(id) + 1 FROM grid)) RETURNING id", false)
	})
	ui.ids("5")
	ui.do(func() { app.confirmExport("json", file+".json") })
	ui.typeText("r")
	ui.waitFor("This runs the write again")
	ui.key(tcell.KeyEscape)
	ui.waitFor("DML cancelled")
	ui.idle()
	if r, err := app.client.Query("SELECT max(id) FROM grid"); err != nil || r.Rows[0][0] != "5" {
		t.Errorf("max(id) = %v, %v", r, err)
	}
}

func TestExportAsksBeforeReplacing(t *testing.T) {
	app, ui := gridApp(t)
	file := filepath.Join(t.TempDir(), "[old].csv")
	if err := os.WriteFile(file, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	content := func() string {
		data, _ := os.ReadFile(file)
		return string(data)
	}
	export := func(answer string) {
		app.tv.QueueUpdateDraw(func() { app.confirmExport("csv", file) })
		ui.waitFor("replace the file")
		ui.typeText(answer)
		ui.key(tcell.KeyEnter)
		ui.waitGone("replace the file")
		ui.idle()
	}
	export("n")
	if content() != "precious" {
		t.Errorf("replaced without consent: %q", content())
	}
	export("y")
	if !strings.HasPrefix(content(), "id,Status") {
		t.Errorf("export = %q", content())
	}

	// A view that writes cannot do so in an export.
	ui.exec("CREATE SEQUENCE reads", "CREATE VIEW counting AS SELECT nextval('reads') AS n")
	ui.do(func() {
		app.curTable = "pgview_restoretest.counting"
		app.resetGrid()
		app.showData()
	})
	ui.do(func() { app.confirmExport("csv", file+"2") })
	ui.waitFor("read-only transaction")
	if _, err := os.Stat(file + "2"); !os.IsNotExist(err) {
		t.Error("a failed export left a file")
	}
}

// Brackets are markup for the UI library, and must not change a name.
func TestNamesWithBrackets(t *testing.T) {
	app, ui := gridApp(t)
	ui.exec(
		`CREATE TABLE "[red]log[-]" (id int PRIMARY KEY, "[blue]c" text)`, `INSERT INTO "[red]log[-]" VALUES (1, '[green]v[]')`,
		`CREATE TABLE " spaced " (id int PRIMARY KEY)`, `INSERT INTO " spaced " VALUES (77)`,
	)
	open := func(search, page string) {
		t.Helper()
		ui.do(app.showTableList)
		ui.typeText("/")
		ui.waitFor("type to filter")
		ui.typeText(search)
		ui.waitFor(search)
		ui.key(tcell.KeyEnter)
		ui.waitFor(page)
		ui.idle()
	}
	open("[red]log", "[green]v[]")
	for _, want := range []string{"[red]log[-]", "[blue]c", "[green]v[]"} {
		ui.waitFor(want)
	}
	ui.typeText("f")
	ui.waitFor("Row Viewer")
	ui.waitFor("[blue]c")
	ui.key(tcell.KeyEscape)
	ui.typeText("d")
	ui.waitFor("[blue]c")
	open(" spaced ", "77")

	// Selected in the list, which shows the name after a space.
	ui.do(func() {
		app.showTableList()
		for row := 1; row < app.tableListWidget.GetRowCount(); row++ {
			app.tableListWidget.Select(row, 0)
			if _, table := app.selectedTable(); table == "[red]log[-]" {
				return
			}
		}
		t.Error("the table is not in the list")
	})
	ui.key(tcell.KeyEnter)
	ui.waitFor("[green]v[]")
}

// Without a row there is nothing to open or copy.
func TestNoRow(t *testing.T) {
	app, ui := gridApp(t)
	ui.typeText("/id=99")
	ui.key(tcell.KeyEnter)
	ui.waitFor("(no rows)")
	ui.typeText("f")
	ui.waitFor("There is no row to open")
	for _, sql := range []string{"SELECT 1 AS one WHERE false", "SELECT nonsense"} {
		ui.do(func() { app.doRunSQL(sql) })
		ui.typeText("f")
		ui.waitFor("There is no row to open")
	}
	ui.waitGone("Row Viewer")
	ui.do(func() { app.doRunSQL("SELECT ''::text AS e, NULL AS n") })
	ui.typeText("y")
	ui.waitFor("Nothing to copy: the value is empty")
	ui.key(tcell.KeyRight)
	ui.typeText("y")
	ui.waitFor("Nothing to copy: the value is NULL")
}

func TestSlashFilter(t *testing.T) {
	app, ui := gridApp(t)
	ui.exec(
		`CREATE TABLE f (id int PRIMARY KEY, j json, b jsonb, t text, "Full Name" text)`,
		`INSERT INTO f VALUES (1, '["Foo", 1]', '["Foo", 1]', 'a_b', 'x y'), (2, '{"k": "foo"}', '{"k": "foo"}', 'axb', 'x'),
			(3, '"foo"', '"foo"', 'a\b', NULL), (4, '42', '42', NULL, ''), (5, NULL, NULL, '100%', 'a=b')`,
	)
	ui.do(func() {
		app.curTable = "pgview_restoretest.f"
		app.resetGrid()
		app.showData()
	})
	filter := func(text string) {
		ui.typeText("/")
		ui.waitFor("freetext…")
		ui.typeText(text)
		ui.key(tcell.KeyEnter)
		ui.idle()
	}
	for _, tc := range []struct{ filter, want string }{
		{"j=foo", "13"}, {"b=foo", "13"}, {"j=42", "4"}, {"b=%foo%", "123"}, {"j!=foo", "245"}, {"b!=foo", "245"},
		{"t=a_b", "1"}, {`t=a\b`, "3"}, {"t=a%", "123"}, {"t!=a_b", "2345"},
		{`"Full Name"=x`, "2"}, {`"full name"="x y"`, "1"}, {`"Full Name"=`, "4"}, {`"a=b"`, "5"}, {"t<>axb id<4", "13"},
	} {
		filter(tc.filter)
		ui.ids(tc.want)
	}
	// A filter that does not work changes nothing.
	for text, message := range map[string]string{"bogus=1": "there is no column bogus", "id>x": "invalid input syntax", "t = 1": "cannot read the filter"} {
		filter(text)
		ui.waitFor(message)
		ui.ids("13")
		app.tv.QueueUpdate(func() {
			if app.grid.filter != "t<>axb id<4" {
				t.Errorf("%s: filter = %q", text, app.grid.filter)
			}
		})
	}
}

// Completion knows the whole text, and what comes before the cursor.
func TestCompletionInEditor(t *testing.T) {
	app, ui := gridApp(t)
	check := func(text, rest, want string) {
		t.Helper()
		openEditor(app, ui, "")
		ui.typeText(text)
		for range []rune(rest) {
			ui.key(tcell.KeyLeft)
		}
		ui.key(tcell.KeyTab)
		ui.typeText("^")
		ui.waitFor(want)
		ui.key(tcell.KeyCtrlL)
		ui.key(tcell.KeyEscape)
		ui.waitGone("<Ctrl+X>")
	}
	check("SELECT am", "", "SELECT amount^")
	check("SELECT am FROM grid", " FROM grid", "SELECT amount^ FROM grid")
	check("SELECT 'äöü', am FROM grid", " FROM grid", "SELECT 'äöü', amount^ FROM grid")
	check("SELECT * FROM grid WHERE sta", "", `WHERE "Status"^`)
	check("SELECT * FROM grid WHERE id ", "", "WHERE id =^")
	check("SELECT * FROM grid WHERE tags ", "", "WHERE tags @>^")
	check("SELECT * FROM cust", "", "FROM customers^")
}
