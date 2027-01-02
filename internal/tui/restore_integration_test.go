//go:build integration

package tui

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/sibasismukherjee/pgview/internal/db"
)

// testClient opens a connection to the test database. The caller closes it.
func testClient(t *testing.T) *db.Client {
	t.Helper()
	client, err := db.Connect(
		cmp.Or(os.Getenv("PGHOST"), "localhost")+":"+cmp.Or(os.Getenv("PGPORT"), "5432"),
		cmp.Or(os.Getenv("PGUSER"), "postgres"), cmp.Or(os.Getenv("PGPASSWORD"), "postgres"),
		cmp.Or(os.Getenv("PGDATABASE"), "pgview_test"), "disable")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// auditedApp returns an App with audit mode on, connected to a database with
// the schema pgview_restoretest.
func auditedApp(t *testing.T) *App {
	t.Helper()
	client := testClient(t)
	t.Cleanup(func() {
		_, _ = client.Exec("DROP SCHEMA IF EXISTS pgview_restoretest CASCADE")
		client.Close()
	})
	for _, sql := range []string{
		"DROP SCHEMA IF EXISTS pgview_restoretest CASCADE",
		"CREATE SCHEMA pgview_restoretest",
		"SET search_path = pgview_restoretest",
		"CREATE TABLE orders (id int PRIMARY KEY, name text)",
		"INSERT INTO orders VALUES (1, 'an order')",
		`CREATE TABLE customers (id int PRIMARY KEY, name text, info jsonb, tags text[], balance numeric(12,4),
			seen timestamptz, raw bytea, day date, ratio float8, len int GENERATED ALWAYS AS (length(name)) STORED)`,
		`INSERT INTO customers VALUES
			(1, E'line one\nline ''two''\r\n-- \\ three', '{"a": {"b": [1, null]}}', '{x,"y z",NULL}', 10.5000,
				'2026-01-02 03:04:05.678901+02', '\x00ff', '2026-02-03', 0.1),
			(2, 'NULL', '[]', '{}', NULL, NULL, NULL, NULL, 'NaN'),
			(3, '', NULL, NULL, 0, 'infinity', '', '0044-03-15 BC', 1e300)`,
		`CREATE TABLE "Line Items" (order_id int, "Pos" int, qty int, PRIMARY KEY (order_id, "Pos"))`,
		`INSERT INTO "Line Items" VALUES (1, 1, 10), (1, 2, 20), (2, 1, 30)`,
		"CREATE TABLE tickets (id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY, title text)",
		"INSERT INTO tickets (title) VALUES ('first'), ('second')",
		"CREATE TABLE nokey (a int)",
		"INSERT INTO nokey VALUES (1)",
		"CREATE TABLE big AS SELECT g AS id, 0 AS n FROM generate_series(1, 1001) g",
		"ALTER TABLE big ADD PRIMARY KEY (id)",
	} {
		if _, err := client.Exec(sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	app := newApp(client, "test", Config{AuditDir: t.TempDir()}, true)
	t.Cleanup(app.finishAudit) // close the files before the directory is removed
	if !app.auditMode {
		t.Fatal("audit mode is off")
	}
	// The table opened last must not matter.
	app.curTable = "pgview_restoretest.orders"
	return app
}

// audited runs SQL as the editor does, without a confirmation.
func (app *App) audited(sql string) (result *db.QueryResult, warning string, err error) {
	err = app.client.Exclusive(context.Background(), func(s *db.Session) (err error) {
		var results []*db.QueryResult
		if results, warning, err = app.execAudited(s, sql, nil); err == nil {
			result = results[0]
		}
		return err
	})
	return result, warning, err
}

func dump(t *testing.T, app *App, table string) string {
	t.Helper()
	r, err := app.client.Query("SELECT x::text FROM " + table + " x ORDER BY 1")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, row := range r.Rows {
		lines = append(lines, row[0])
	}
	return strings.Join(lines, "\n")
}

// undo does what the undo command does: tac | grep -v '^--' | psql.
func undo(t *testing.T, app *App) (stmts int) {
	t.Helper()
	data, err := os.ReadFile(app.restoreLogger.Path())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	slices.Reverse(lines)
	for _, line := range lines {
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		stmts++
		if _, err := app.client.Exec(line); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
	}
	return stmts
}

func TestRestoreRoundTrip(t *testing.T) {
	app := auditedApp(t)
	tables := []string{"orders", "customers", `"Line Items"`, "tickets", "nokey"}
	before := map[string]string{}
	for _, table := range tables {
		before[table] = dump(t, app, table)
	}

	for _, sql := range []string{
		"UPDATE customers SET name = 'changed' WHERE id = 1",
		"UPDATE pgview_restoretest.customers AS c SET name = upper(name), info = '{}', tags = NULL, balance = 1, seen = now(), raw = NULL, day = NULL, ratio = 0",
		"UPDATE customers SET balance = -1 WHERE id IN (SELECT o.id FROM orders o WHERE o.name = 'an order') RETURNING id",
		`UPDATE "Line Items" SET qty = 0 WHERE order_id = 1 AND "Pos" = 2`,
		`UPDATE "Line Items" l SET qty = l.qty + o.id FROM orders o, customers c WHERE o.id = l.order_id`,
		"INSERT INTO customers (id, name) VALUES (10, 'a'), (11, 'b'), (12, 'c'); -- three",
		"INSERT INTO \"Line Items\" VALUES (9, 1, 1), (9, 2, 2) RETURNING qty",
		"INSERT INTO orders VALUES (1, 'duplicate'), (2, 'new') ON CONFLICT DO NOTHING",
		"DELETE FROM tickets t USING orders o WHERE t.id = o.id",
		"DELETE FROM nokey",
		"DELETE FROM customers",
	} {
		_, notUndoable, err := app.audited(sql)
		if err != nil || notUndoable != "" {
			t.Errorf("%s: %v, not undoable: %q", sql, err, notUndoable)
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

	log, err := os.ReadFile(app.auditLogger.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "pgview_restoretest.customers") || strings.Contains(strings.SplitN(string(log), "\"UPDATE customers", 2)[0], "restoretest.orders") {
		t.Errorf("the audit log must name the table in the SQL:\n%s", log)
	}
}

func TestInsertResultIsUnchanged(t *testing.T) {
	app := auditedApp(t)
	r, _, err := app.audited("INSERT INTO orders VALUES (5, 'x'), (6, 'y') RETURNING name")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Columns, []string{"name"}) || len(r.Rows) != 2 || !slices.Equal(r.Rows[1], []string{"y"}) || r.Tag != "INSERT 0 2" {
		t.Errorf("result = %+v", r)
	}
	r, _, err = app.audited("INSERT INTO orders VALUES (7, 'z')")
	if err != nil || len(r.Columns) != 0 || len(r.Rows) != 0 {
		t.Errorf("result = %+v, %v", r, err)
	}
}

func TestNotUndoable(t *testing.T) {
	app := auditedApp(t)
	for _, tc := range []struct{ sql, reason string }{
		{"UPDATE nokey SET a = 2", "no primary key"},
		{"INSERT INTO nokey VALUES (3)", "no primary key"},
		{"UPDATE orders SET id = 3 WHERE id = 1", "changes the primary key"},
		{"UPDATE big SET n = 1", "more than 1000 rows"},
		{"INSERT INTO orders VALUES (3, 'x') ON CONFLICT (id) DO UPDATE SET name = 'x'", "ON CONFLICT"},
		{"UPDATE orders SET name = 'a'; UPDATE orders SET name = 'b'", "several statements"},
		{"TRUNCATE nokey", "TRUNCATE"},
		{"WITH d AS (DELETE FROM orders RETURNING *) SELECT * FROM d", "WITH clause"},
		{"DROP TABLE nokey", "only INSERT, UPDATE, and DELETE"},
	} {
		_, reason, err := app.audited(tc.sql)
		if err != nil || !strings.Contains(reason, tc.reason) {
			t.Errorf("%s: reason %q, %v; want %q", tc.sql, reason, err, tc.reason)
		}
		data, _ := os.ReadFile(app.restoreLogger.Path())
		if !strings.Contains(string(data), "-- Original : "+tc.sql) || !strings.Contains(string(data), tc.reason) {
			t.Errorf("%s: not recorded in the restore file", tc.sql)
		}
	}
	if n := undo(t, app); n != 0 {
		t.Errorf("%d restore statements, want none", n)
	}

	// Nothing to record: a query, a failed write, and a write without effect.
	before, _ := os.ReadFile(app.restoreLogger.Path())
	for _, sql := range []string{"SELECT 1", "UPDATE missing SET a = 1", "UPDATE big SET n = 2 WHERE id = -1"} {
		if _, reason, _ := app.audited(sql); reason != "" {
			t.Errorf("%s: %s", sql, reason)
		}
	}
	if after, _ := os.ReadFile(app.restoreLogger.Path()); len(after) != len(before) {
		t.Errorf("unexpected entries:\n%s", after[len(before):])
	}
}

// TestNotUndoableFooter runs SQL as the editor does and expects a warning.
func TestNotUndoableFooter(t *testing.T) {
	app := auditedApp(t)
	ui := startUI(t, app)
	ui.do(func() { app.doRunSQL("TRUNCATE nokey") })
	ui.waitFor("cannot be undone with the restore file: TRUNCATE")
	ui.do(func() { app.doRunSQL("UPDATE customers SET name = 'x' WHERE id = 1") })
	ui.waitGone("cannot be undone")
}

func TestRowEditorRestore(t *testing.T) {
	app := auditedApp(t)
	before := dump(t, app, "orders")
	ui := startUI(t, app)
	app.tv.QueueUpdateDraw(app.showData)
	ui.waitFor("an order")
	ui.typeText("f")
	ui.waitFor("Value")
	ui.key(tcell.KeyDown)
	ui.typeText("e")
	ui.typeText(" edited")
	ui.key(tcell.KeyEnter)
	ui.waitFor("an order edited")
	ui.key(tcell.KeyCtrlS)
	ui.waitFor("● UPDATE")
	app.tv.Stop()
	ui.waitStopped()
	if dump(t, app, "orders") == before {
		t.Fatal("the edit was not saved")
	}
	undo(t, app)
	if got := dump(t, app, "orders"); got != before {
		t.Errorf("after undo: %s, want %s", got, before)
	}
}

// The confirmation depends on the estimated number of changed rows.
func TestConfirmThreshold(t *testing.T) {
	app := auditedApp(t)
	if _, err := app.client.Exec("ANALYZE big"); err != nil {
		t.Fatal(err)
	}
	app.dmlConfirmThreshold = 50
	ui := startUI(t, app)
	run := func(sql string) { app.tv.QueueUpdateDraw(func() { app.executeWithGuards(sql, false) }) }
	run("UPDATE big SET n = 1 WHERE id = 5")
	ui.waitFor("1 row  ·")
	run("UPDATE big SET n = 2 WHERE id <= 500")
	ui.waitFor("High-impact DML")
	ui.waitGone("affected:  unknown")
	ui.key(tcell.KeyEscape)
	ui.waitFor("DML cancelled")
	run("INSERT INTO big SELECT g, 0 FROM generate_series(2000, 2100) g")
	ui.waitFor("affected:  101")
	ui.key(tcell.KeyEscape)
	ui.waitFor("DML cancelled")
	run("SELECT '[true]'::json AS flags")
	ui.waitFor("[true]")
}
