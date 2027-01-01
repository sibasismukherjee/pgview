//go:build integration

package tui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func (ui *testUI) exec(stmts ...string) {
	ui.t.Helper()
	for _, sql := range stmts {
		if _, err := ui.app.client.Exec(sql); err != nil {
			ui.t.Fatalf("%s: %v", sql, err)
		}
	}
}

// confirm answers an open question with yes.
func (ui *testUI) confirm() {
	ui.typeText("confirm")
	ui.key(tcell.KeyEnter)
}

// Nothing may run before the answer, and everything after it.
func TestConfirmBeforeRunning(t *testing.T) {
	app := auditedApp(t)
	app.dmlConfirmThreshold = 50
	ui := startUI(t, app)
	tables := func() string {
		return dump(t, app, "orders") + "|" + dump(t, app, "nokey") + "|" + dump(t, app, `"Line Items"`)
	}
	ui.exec("CREATE PROCEDURE wipe() LANGUAGE sql AS 'DELETE FROM orders'")

	for _, tc := range []struct{ sql, title string }{
		{"SELECT 1; DELETE FROM orders", "2 statements at once"},
		{"DELETE FROM orders WHERE id = 1; DELETE FROM nokey", "2 statements at once"},
		{"DELETE FROM orders", "No WHERE clause"},
		{"-- WHERE\nDELETE FROM orders /* WHERE id = 2 */", "No WHERE clause"},
		{"WITH d AS (DELETE FROM orders RETURNING *) SELECT * FROM d", "DELETE — pgview cannot tell"},
		{"DO $$ BEGIN DELETE FROM orders; END $$", "DO — pgview cannot tell"},
		{"CALL wipe()", "CALL — pgview cannot tell"},
		{"EXPLAIN ANALYZE DELETE FROM orders", "DELETE — pgview cannot tell"},
		{"TRUNCATE orders", "deletes all rows"},
	} {
		before := tables()
		run := func() { app.tv.QueueUpdateDraw(func() { app.executeWithGuards(tc.sql, false) }) }
		run()
		ui.waitFor(tc.title)
		ui.key(tcell.KeyEscape)
		ui.idle()
		ui.waitFor("DML cancelled, nothing was run")
		if got := tables(); got != before {
			t.Errorf("%s: changed without consent: %s", tc.sql, got)
		}
		run()
		ui.waitFor(tc.title)
		ui.confirm()
		ui.idle()
		if got := dump(t, app, "orders"); got != "" {
			t.Errorf("%s: not run after the confirmation: %s", tc.sql, got)
		}
		ui.exec("INSERT INTO orders VALUES (1, 'an order')", "TRUNCATE nokey", "INSERT INTO nokey VALUES (1)")
	}
	log, err := os.ReadFile(app.auditLogger.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "nothing was run") && !strings.Contains(string(log), "at confirmation prompt") {
		t.Errorf("cancelled writes are missing in the audit log:\n%s", log)
	}

	// These need no question.
	for _, sql := range []string{"SELECT * FROM orders FOR UPDATE", "EXPLAIN DELETE FROM orders", "UPDATE orders SET name = name WHERE id = 1"} {
		ui.do(func() { app.executeWithGuards(sql, false) })
		ui.waitFor("SQL Result")
	}
}

// The planner expects 5 rows for this condition.
func TestConfirmRealRows(t *testing.T) {
	const sql = "UPDATE big SET n = 1 WHERE id % 1 = 0"
	app := auditedApp(t)
	app.dmlConfirmThreshold = 50
	ui := startUI(t, app)
	ui.exec("ANALYZE big")
	before := dump(t, app, "big")
	for _, userTransaction := range []bool{false, true} {
		if userTransaction {
			ui.do(func() { app.doRunSQL("BEGIN") })
		}
		app.tv.QueueUpdateDraw(func() { app.executeWithGuards(sql, false) })
		ui.waitFor("not committed yet")
		ui.waitFor("Rows changed:  1001")
		ui.key(tcell.KeyEscape)
		ui.idle()
		ui.waitFor("its changes were rolled back")
		if dump(t, app, "big") != before {
			t.Error("the write was not rolled back")
		}
		if app.client.InTransaction() != userTransaction {
			t.Errorf("in a transaction: %v, want %v", !userTransaction, userTransaction)
		}
	}
	ui.exec("ROLLBACK")
	app.tv.QueueUpdateDraw(func() { app.executeWithGuards(sql, false) })
	ui.waitFor("not committed yet")
	ui.confirm()
	ui.idle()
	if dump(t, app, "big") == before || app.client.InTransaction() {
		t.Error("the write was not committed")
	}
}

// The restore file only has what was committed, and pgview leaves the
// transaction of the user alone.
func TestUserTransaction(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	before := dump(t, app, "orders")
	run := func(stmts ...string) {
		t.Helper()
		for _, sql := range stmts {
			ui.do(func() { app.doRunSQL(sql) })
		}
	}
	entries := func() int {
		data, err := os.ReadFile(app.restoreLogger.Path())
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), "-- Original : ")
	}

	run("BEGIN", "UPDATE orders SET name = 'a' WHERE id = 1")
	ui.waitFor("TX OPEN")
	openRow(app, ui, "orders", 1)
	ui.typeText("eb")
	ui.key(tcell.KeyEnter)
	ui.waitFor("(edited)")
	ui.key(tcell.KeyCtrlS)
	ui.waitGone("(edited)")
	ui.idle()
	if got := dump(t, app, "orders"); got != "(1,ab)" || !app.client.InTransaction() {
		t.Errorf("orders = %s, in transaction %v", got, app.client.InTransaction())
	}
	if n := entries(); n != 0 {
		t.Errorf("%d entries before the commit", n)
	}
	ui.typeText("")
	app.tv.QueueUpdateDraw(app.toggleAuditMode)
	ui.waitFor("Finish the open transaction first")
	ui.key(tcell.KeyEscape)
	run("ROLLBACK")
	ui.waitGone("TX OPEN")
	if got := dump(t, app, "orders"); got != before || entries() != 0 {
		t.Errorf("after ROLLBACK: %s, %d entries", got, entries())
	}

	// A failed transaction commits nothing.
	run("BEGIN", "UPDATE orders SET name = 'a' WHERE id = 1", "SELECT 1/0")
	ui.waitFor("TX FAILED")
	run("COMMIT")
	if got := dump(t, app, "orders"); got != before || entries() != 0 {
		t.Errorf("after a failed COMMIT: %s, %d entries", got, entries())
	}

	run("BEGIN", "UPDATE orders SET name = 'kept' WHERE id = 1", "SAVEPOINT a",
		"INSERT INTO orders VALUES (2, 'gone')", "SAVEPOINT b", "INSERT INTO orders VALUES (3, 'gone')",
		"ROLLBACK TO a", "INSERT INTO orders VALUES (4, 'kept')", "RELEASE a", "COMMIT")
	if got := dump(t, app, "orders"); got != "(1,kept)\n(4,kept)" || entries() != 2 {
		t.Errorf("after COMMIT: %s, %d entries", got, entries())
	}
	undo(t, app)
	if got := dump(t, app, "orders"); got != before {
		t.Errorf("after undo: %s", got)
	}
}

// Leaving with an open transaction would silently drop its changes.
func TestLeaveTransaction(t *testing.T) {
	app := auditedApp(t)
	setTestHome(t, t.TempDir())
	ui := startUI(t, app)
	ui.do(func() { app.doRunSQL("BEGIN") })
	ui.do(app.showTableList) // q quits there
	for _, leave := range []func(){
		func() { ui.typeText("q") },
		func() { ui.key(tcell.KeyCtrlC) },
		func() { ui.key(tcell.KeyCtrlN) },
	} {
		leave()
		ui.waitFor("a transaction is open")
		ui.typeText("n")
		ui.key(tcell.KeyEnter)
		ui.waitGone("a transaction is open")
		ui.waitFor("nokey")
	}
	ui.typeText("q")
	ui.waitFor("a transaction is open")
	ui.typeText("y")
	ui.key(tcell.KeyEnter)
	ui.waitStopped()
}

// Foreign keys pass a change on to other tables, here over several levels, to
// the table itself, and in a circle.
func TestRestoreCascades(t *testing.T) {
	app := auditedApp(t)
	for _, sql := range []string{
		"CREATE TABLE boss (id int PRIMARY KEY, code text UNIQUE, parent int REFERENCES boss ON DELETE CASCADE)",
		"CREATE TABLE team (id int PRIMARY KEY, boss int REFERENCES boss ON DELETE CASCADE, code text REFERENCES boss (code) ON UPDATE CASCADE)",
		"CREATE TABLE member (id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY, team int DEFAULT 20 REFERENCES team ON DELETE SET DEFAULT, note text)",
		"CREATE TABLE badge (team int, member int REFERENCES member ON DELETE CASCADE, lead int REFERENCES team ON DELETE SET NULL, PRIMARY KEY (team, member))",
		`CREATE TABLE "Task" (id int PRIMARY KEY, team int REFERENCES team ON DELETE CASCADE) PARTITION BY RANGE (id)`,
		`CREATE TABLE task1 PARTITION OF "Task" FOR VALUES FROM (0) TO (100)`,
		"INSERT INTO boss VALUES (1, 'x', NULL), (2, 'y', 1), (3, 'z', 2), (9, 'n', NULL)",
		"INSERT INTO team VALUES (10, 1, 'x'), (11, 3, 'z'), (20, 9, 'n')",
		"INSERT INTO member (team, note) VALUES (10, E'two\nlines'), (11, 'b'), (20, 'c')",
		"INSERT INTO badge VALUES (1, 1, 10), (2, 2, 11), (3, 3, 20)",
		`INSERT INTO "Task" VALUES (1, 10), (2, 11), (3, 20)`,
	} {
		if _, err := app.client.Exec(sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	tables := []string{"boss", "team", "member", "badge", `"Task"`}
	before := map[string]string{}
	for _, table := range tables {
		before[table] = dump(t, app, table)
	}
	for _, sql := range []string{
		"UPDATE boss SET code = code || '2' WHERE id < 9",
		"DELETE FROM badge WHERE team = 1",
		"DELETE FROM boss WHERE id = 1",
	} {
		if _, warning, err := app.audited(sql); err != nil || warning != "" {
			t.Errorf("%s: %v, %q", sql, err, warning)
		}
	}
	for _, table := range tables {
		if dump(t, app, table) == before[table] {
			t.Errorf("%s was not changed", table)
		}
	}
	undo(t, app)
	for _, table := range tables {
		if got := dump(t, app, table); got != before[table] {
			t.Errorf("%s after undo:\n%s\nwant:\n%s", table, got, before[table])
		}
	}
}

// What the restore file cannot cover gives a warning.
func TestRestoreWarnings(t *testing.T) {
	app := auditedApp(t)
	for _, sql := range []string{
		"CREATE FUNCTION log_it() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN INSERT INTO nokey VALUES (7); RETURN NULL; END'",
		"CREATE TRIGGER note_change AFTER UPDATE ON orders FOR EACH ROW EXECUTE PROCEDURE log_it()",
		"CREATE TABLE loose (order_id int REFERENCES orders ON DELETE SET NULL)",
		"INSERT INTO loose VALUES (1)",
	} {
		if _, err := app.client.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ sql, want string }{
		{"UPDATE orders SET name = 'x' WHERE id = 1", "trigger note_change on orders"},
		{"DELETE FROM orders WHERE id = 1", "loose change through a foreign key"},
	} {
		_, warning, err := app.audited(tc.sql)
		if err != nil || !strings.Contains(warning, tc.want) {
			t.Errorf("%s: %q, %v; want %q", tc.sql, warning, err, tc.want)
		}
		if data, _ := os.ReadFile(app.restoreLogger.Path()); !strings.Contains(string(data), tc.want) {
			t.Errorf("%s: the restore file lacks the warning", tc.sql)
		}
	}
}

// The text NULL is not a missing value, in any view.
func TestTextNULL(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.exec("CREATE TABLE words (id int PRIMARY KEY, w text)", "INSERT INTO words VALUES (1, 'NULL'), (2, NULL), (3, '')")
	app.curTable = "pgview_restoretest.words"
	ui.do(app.showData)
	ui.waitFor("∅")
	app.tv.QueueUpdate(func() {
		if got := app.dataWidget.GetCell(1, 1).Text; strings.TrimSpace(got) != "NULL" {
			t.Errorf("the text NULL is shown as %q", got)
		}
	})
	value := func(id int) string {
		r, err := app.client.Query(fmt.Sprintf("SELECT COALESCE(quote_literal(w), 'missing') FROM words WHERE id = %d", id))
		if err != nil {
			t.Fatal(err)
		}
		return r.Rows[0][0]
	}
	// Opening and accepting a field changes nothing.
	openRow(app, ui, "words", 1)
	ui.typeText("e")
	ui.key(tcell.KeyEnter)
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("No changes")
	if got := value(1); got != "'NULL'" {
		t.Errorf("value = %s", got)
	}
	ui.typeText("ex")
	ui.key(tcell.KeyEnter)
	ui.waitFor("(edited)")
	ui.typeText("e")
	ui.key(tcell.KeyCtrlU)
	ui.typeText("null")
	ui.key(tcell.KeyEnter)
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("Saved")
	ui.idle()
	if got := value(1); got != "missing" {
		t.Errorf("value = %s, want NULL", got)
	}
}

// A DDL tab is only useful if its SQL creates the same table.
func TestDDLRoundTrip(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.exec(
		`CREATE TABLE "Full [x]" (id bigint GENERATED BY DEFAULT AS IDENTITY, "Name" varchar(20) COLLATE "C" NOT NULL DEFAULT 'a[b]',
			n numeric(8,2) CHECK (n > 0), total numeric GENERATED ALWAYS AS (n * 2) STORED, old serial, tags text[] DEFAULT '{}',
			order_id int REFERENCES orders (id) ON DELETE CASCADE DEFERRABLE,
			PRIMARY KEY (id), CONSTRAINT "u [1]" UNIQUE ("Name", n), EXCLUDE USING btree (old WITH =))`,
		`CREATE INDEX "i [2]" ON "Full [x]" (lower("Name")) WHERE n > 1`,
		"CREATE TABLE parts (id int NOT NULL, day date NOT NULL, PRIMARY KEY (id, day)) PARTITION BY RANGE (day)",
		"CREATE TABLE parts1 PARTITION OF parts FOR VALUES FROM ('2026-01-01') TO ('2027-01-01')",
		"CREATE UNLOGGED TABLE fast (a int)",
		"CREATE TABLE child (b int) INHERITS (fast)",
		"CREATE VIEW seen AS SELECT id, name FROM orders WHERE name <> '[red]'",
	)
	ddl := func(table string) string {
		t.Helper()
		ui.do(func() {
			app.curTable = "pgview_restoretest." + table
			app.showSchema()
		})
		text := ""
		app.tv.QueueUpdate(func() { text = app.schemaDDLV.GetText(true) })
		if !strings.Contains(text, "CREATE") {
			t.Fatalf("%s: no DDL: %s", table, text)
		}
		return text
	}
	tables := []string{"Full [x]", "parts", "parts1", "fast", "child", "seen"}
	before := map[string]string{}
	for _, table := range tables {
		before[table] = ddl(table)
	}
	ui.exec(`DROP VIEW seen`, `DROP TABLE child, fast, parts, "Full [x]"`)
	for _, table := range tables {
		ui.exec(before[table])
	}
	for _, table := range tables {
		if got := ddl(table); got != before[table] {
			t.Errorf("%s:\n%s\nwant:\n%s", table, got, before[table])
		}
	}
	// The sequence of a serial column belongs to the column again.
	ui.exec(`DROP TABLE "Full [x]"`)
	r, err := app.client.Query("SELECT relname FROM pg_class WHERE relkind = 'S' AND relnamespace = 'pgview_restoretest'::regnamespace")
	if err != nil || slices.ContainsFunc(r.Rows, func(row []string) bool { return strings.Contains(row[0], "Full") }) {
		t.Errorf("sequences left: %v, %v", r.Rows, err)
	}
}
