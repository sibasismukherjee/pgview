//go:build integration

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/sibasismukherjee/pgview/internal/db"
)

func TestSeveralResults(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.do(func() { app.doRunSQL("SELECT 'first' AS a; SELECT 'second' AS b; UPDATE big SET n = 5 WHERE id <= 7") })
	ui.waitFor("result 2 of 3")
	ui.waitFor("second")
	ui.waitFor("7 rows") // of the UPDATE, in the line at the bottom
	ui.typeText("]")
	ui.waitFor("result 3 of 3")
	ui.waitFor("UPDATE 7")
	ui.typeText("]") // stays
	ui.typeText("[")
	ui.waitFor("result 2 of 3")
	ui.typeText("[")
	ui.waitFor("result 1 of 3")
	ui.waitFor("first")

	// The export has the result on the screen.
	path := filepath.Join(t.TempDir(), "out.csv")
	ui.do(func() { app.doExport("csv", path, false) })
	if got, err := os.ReadFile(path); err != nil || string(got) != "a\nfirst\n" {
		t.Errorf("export = %q, %v", got, err)
	}

	ui.do(func() { app.doRunSQL("SELECT 1 AS one; SELECT 1/0") })
	ui.waitFor("division by zero")
	ui.typeText("[")
	ui.waitFor("only one result")
}

func TestRowLimit(t *testing.T) {
	app := auditedApp(t)
	app.cfg.RowLimit = 100
	ui := startUI(t, app)
	ui.do(func() { app.doRunSQL("SELECT * FROM big") })
	ui.waitFor("first 100 rows, there are more")
	path := filepath.Join(t.TempDir(), "out.csv")
	ui.do(func() { app.doExport("csv", path, false) })
	ui.waitFor("Exported only the first 100 rows")
	if got, _ := os.ReadFile(path); strings.Count(string(got), "\n") != 101 {
		t.Errorf("export has %d lines", strings.Count(string(got), "\n"))
	}

	ui.do(func() { app.doRunSQL("SELECT * FROM big WHERE id <= 100") })
	ui.waitGone("there are more")

	// A large result that never ends is stopped, and the connection stays usable.
	ui.do(func() { app.doRunSQL("SELECT g, pg_sleep(0.001) FROM generate_series(1, 1000000) g") })
	ui.waitUntil("the limit", func(s string) bool {
		return strings.Contains(s, "first 100 rows, there are more") && strings.Contains(s, "pg_sleep")
	})
	ui.do(func() { app.doRunSQL("SELECT 'usable' AS state") })
	ui.waitFor("usable")

	// Every inserted row can still be undone.
	ui.exec("CREATE TABLE ins (id int PRIMARY KEY)")
	ui.do(func() { app.doRunSQL("INSERT INTO ins SELECT generate_series(1, 150)") })
	sql, err := os.ReadFile(app.restoreLogger.Path())
	if n := strings.Count(string(sql), `DELETE FROM "pgview_restoretest"."ins"`); err != nil || n != 150 {
		t.Errorf("%d rows in the restore file, want 150 (%v)", n, err)
	}
}

func TestMaterializedView(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.exec("CREATE MATERIALIZED VIEW totals AS SELECT id, n::numeric(8,2) AS amount, ARRAY['x']::text[] AS tags FROM big WHERE id <= 3")
	ui.do(app.showTableList)
	ui.waitFor("MATERIALIZED VIEW")
	ui.do(func() {
		app.curTable = "pgview_restoretest.totals"
		app.showSchema()
	})
	ui.waitFor("numeric(8,2)")
	ui.waitFor("text[]")
	ui.typeText("4")
	ui.waitFor("CREATE MATERIALIZED VIEW")
	ui.typeText("1")
	ui.key(tcell.KeyEnter)
	ui.waitFor("3 rows")

	// Going back selects the table that was open.
	ui.key(tcell.KeyEscape)
	ui.waitFor("Tables")
	app.tv.QueueUpdate(func() {
		if _, table := app.selectedTable(); table != "totals" {
			t.Errorf("selected %q", table)
		}
	})
	ui.typeText("r")
	app.tv.QueueUpdate(func() {
		if _, table := app.selectedTable(); table != "totals" {
			t.Errorf("after refreshing: selected %q", table)
		}
	})
	// Esc in the SQL editor returns to where it was opened.
	ui.typeText("e")
	ui.waitFor("SQL Editor")
	ui.key(tcell.KeyEscape)
	ui.waitGone("SQL Editor")
	ui.waitFor("MATERIALIZED VIEW")
}

func TestPagingEnds(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.exec("CREATE TABLE paged AS SELECT g AS id FROM generate_series(1, 400) g", "ALTER TABLE paged ADD PRIMARY KEY (id)")
	ui.do(func() {
		app.curTable = "pgview_restoretest.paged"
		app.resetGrid()
		app.showData()
	})
	ui.waitFor("200 rows")
	ui.typeText("p")
	ui.waitFor("This is the first page")
	ui.typeText("n")
	ui.waitFor("offset 200")
	ui.typeText("n")
	ui.waitFor("This is the last page")
	ui.waitFor("offset 200")
	app.tv.QueueUpdate(func() {
		if got := app.dataGridCellValue(200, 0); got != "400" {
			t.Errorf("last row = %s", got)
		}
		if !strings.Contains(app.lastSQL, "LIMIT 200 ") {
			t.Errorf("SQL = %s", app.lastSQL)
		}
	})
}

func TestRemoveLastFilter(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.do(func() {
		app.curTable = "pgview_restoretest.big"
		app.resetGrid()
		app.showData()
	})
	for _, f := range []columnFilter{{col: "id", op: ">", val: "10", oid: oidInt4}, {col: "id", op: "<", val: "13", oid: oidInt4}} {
		ui.do(func() { app.changeGrid(func(g *gridState) { g.filters = append(g.filters, f) }) })
	}
	ui.waitFor("2 rows")
	ui.typeText("x")
	ui.waitFor("200 rows")
	ui.waitFor("id > ")
	ui.waitGone("id < ")
	ui.typeText("x")
	ui.waitGone("id > ")
	ui.typeText("x")
	ui.waitFor("There is no filter")
}

// Each type is compared as it is shown, so an unchanged row can always be saved.
func TestSaveUnchangedTypes(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	types := [][2]string{
		{"float8", "0.1"}, {"float4", "1.1"}, {"numeric", "1.500"}, {"char(5)", "ab"}, {"inet", "10.0.0.1"}, {"cidr", "10.0.0.0/8"},
		{"json", `{"b": 1,  "a": 2}`}, {"jsonb", `{"a": 1}`}, {"bool", "true"}, {"bytea", `\x00ff`}, {"timestamptz", "2026-01-02 03:04:05.678+02"},
		{"interval", "1 day 02:00"}, {"text[]", `{a,"b c"}`}, {"text", "two\nlines"}, {"text", ""}, {"xml", "<a/>"}, {"point", "(1,2)"}, {"text", db.Null}, {"bool", db.Null},
	}
	ui.exec("CREATE TABLE typed (id int PRIMARY KEY)", "INSERT INTO typed VALUES (1)")
	for i, c := range types {
		ui.exec(fmt.Sprintf("ALTER TABLE typed ADD c%d %s", i, c[0]))
		if c[1] != db.Null {
			ui.exec(fmt.Sprintf("UPDATE typed SET c%d = %s", i, pgQuoteLiteral(c[1])))
		}
	}
	r, err := app.client.Query("SELECT * FROM typed")
	if err != nil {
		t.Fatal(err)
	}
	for i := range types {
		fields := make([]rowField, len(r.Columns))
		for j, name := range r.Columns {
			fields[j] = rowField{col: name, origVal: r.Rows[0][j], newVal: r.Rows[0][j], oid: r.ColumnOIDs[j]}
		}
		f := &fields[i+1]
		f.newVal, f.modified = db.Null, true
		sql, err := buildRowUpdate("pgview_restoretest", "typed", fields, []string{"id"})
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []string{"BEGIN", sql, "ROLLBACK"} {
			tag, err := app.client.Exec(stmt)
			if err != nil || stmt == sql && tag != "UPDATE 1" {
				t.Errorf("%s %q: %s, %v", types[i][0], f.origVal, tag, err)
			}
		}
	}
}

// A change by someone else is not overwritten without a warning.
func TestSaveConflict(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	openRow(app, ui, "orders", 1)
	ui.typeText("e")
	ui.typeText(" mine")
	ui.key(tcell.KeyEnter)
	ui.waitFor("(edited)")
	app.tv.QueueUpdate(func() { _, _ = app.client.Exec("UPDATE orders SET name = 'theirs'") })
	ui.key(tcell.KeyCtrlS)
	ui.waitFor(`name is now "theirs"`)
	ui.waitFor("an order mine  (edited)")
	if got := dump(t, app, "orders"); !strings.Contains(got, "theirs") {
		t.Errorf("orders = %s", got)
	}
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("Saved: UPDATE 1")
	if got := dump(t, app, "orders"); !strings.Contains(got, "an order mine") {
		t.Errorf("orders = %s", got)
	}
}

func TestRowViewAsksBeforeDiscarding(t *testing.T) {
	app := auditedApp(t)
	app.dmlConfirmThreshold = -1
	ui := startUI(t, app)
	openRow(app, ui, "orders", 1)
	ui.typeText("e")
	ui.typeText("!")
	ui.key(tcell.KeyEnter)
	ui.waitFor("(edited)")
	ui.key(tcell.KeyEscape)
	ui.waitFor("discard 1 unsaved change(s)?")
	ui.key(tcell.KeyEscape)
	ui.waitGone("discard 1")
	ui.waitFor("(edited)")

	// With -1, saving asks as well.
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("Save this row")
	ui.key(tcell.KeyEscape)
	ui.waitFor("Not saved, your changes are still here")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("Save this row")
	ui.confirm()
	ui.waitFor("Saved: UPDATE 1")
	if got := dump(t, app, "orders"); !strings.Contains(got, "an order!") {
		t.Errorf("orders = %s", got)
	}

	ui.typeText("e")
	ui.typeText("?") // a character, not the help
	ui.key(tcell.KeyEnter)
	ui.waitFor("an order!?")
	ui.key(tcell.KeyEscape)
	ui.waitFor("discard 1")
	ui.typeText("y")
	ui.key(tcell.KeyEnter)
	ui.waitGone("Row Viewer")
}

func TestLineBreaks(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.exec("UPDATE orders SET name = E'one\\ntwo'")
	openRow(app, ui, "orders", 1)
	ui.waitFor("one↵two")
	ui.waitUntil("the full value", func(s string) bool {
		for _, line := range strings.Split(s, "\n") {
			if strings.Trim(line, " │") == "two" {
				return true
			}
		}
		return false
	})
	ui.typeText("e")
	ui.waitFor("Edit name")
	ui.typeText("zero ")
	ui.key(tcell.KeyEscape)
	ui.waitFor("discard the changes to this text?")
	ui.key(tcell.KeyEscape)
	ui.waitGone("discard the changes")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("zero one↵two  (edited)")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("Saved: UPDATE 1")
	r, err := app.client.Query("SELECT name FROM orders")
	if err != nil || r.Rows[0][0] != "zero one\ntwo" {
		t.Errorf("name = %q, %v", r.Rows[0][0], err)
	}
}

func TestEverySessionIsListed(t *testing.T) {
	app := auditedApp(t)
	app.toggleAuditMode() // off
	if err := app.startAudit(); err != nil {
		t.Fatal(err)
	}
	app.finishAudit()
	if len(app.auditSummaries) != 2 || app.auditSummaries[0].restorePath == app.auditSummaries[1].restorePath {
		t.Errorf("summaries = %+v", app.auditSummaries)
	}
	if cmd := app.auditSummaries[0].undoCommand; !strings.Contains(cmd, " -h "+os.Getenv("PGHOST")+" ") {
		t.Errorf("undo command = %s", cmd)
	}
}

func TestAuditMustStart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	app := auditedApp(t)
	app.finishAudit()
	err := Run(app.client, "test", Config{AuditDir: filepath.Join(file, "sub")}, true)
	if err == nil || !strings.Contains(err.Error(), "audit mode could not start") {
		t.Errorf("err = %v", err)
	}
}
