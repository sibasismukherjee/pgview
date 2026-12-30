//go:build integration

package tui

import (
	"cmp"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/sibasismukherjee/pgview/internal/config"
	"github.com/sibasismukherjee/pgview/internal/db"
)

// TestConnectionSwitch goes from the startup picker to a table, then switches
// to another database with Ctrl+N and back with :connect, auditing throughout.
func TestConnectionSwitch(t *testing.T) {
	host := cmp.Or(os.Getenv("PGHOST"), "localhost")
	port, err := strconv.Atoi(cmp.Or(os.Getenv("PGPORT"), "5432"))
	if err != nil {
		t.Fatal(err)
	}
	user := cmp.Or(os.Getenv("PGUSER"), "postgres")
	password := cmp.Or(os.Getenv("PGPASSWORD"), "postgres")
	dbname := cmp.Or(os.Getenv("PGDATABASE"), "pgview_test")

	setup, err := db.Connect(net.JoinHostPort(host, strconv.Itoa(port)), user, password, dbname, "disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = setup.Exec("DROP SCHEMA IF EXISTS pgview_tuitest CASCADE")
		setup.Close()
	})
	for _, sql := range []string{
		"DROP SCHEMA IF EXISTS pgview_tuitest CASCADE",
		"CREATE SCHEMA pgview_tuitest",
		"CREATE TABLE pgview_tuitest.gadgets (id int PRIMARY KEY, label text)",
		"INSERT INTO pgview_tuitest.gadgets VALUES (1, 'sprocket')",
	} {
		if _, err := setup.Exec(sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	home := t.TempDir()
	setTestHome(t, home)
	path := filepath.Join(home, ".pgview", "connections.json")
	for _, c := range []config.Connection{
		{Name: "first", Host: host, Port: port, DBName: dbname, User: user, SSLMode: "disable"},
		{Name: "second", Host: host, Port: port, DBName: "template1", User: user, SSLMode: "disable"},
	} {
		if err := config.AddConnection(path, c); err != nil {
			t.Fatal(err)
		}
	}

	app := newApp(nil, "test", Config{}, true)
	ui := startUI(t, app)
	login := func() {
		ui.key(tcell.KeyEnter)
		ui.waitFor("password for")
		ui.typeText(password)
		ui.key(tcell.KeyEnter)
	}

	ui.waitFor("second")
	login()
	ui.waitFor(user + "@" + dbname)
	ui.waitFor("AUDIT")
	var first *db.Client
	app.tv.QueueUpdate(func() { first = app.client })

	// Open the table through fuzzy search and write to it, so that the audit
	// session has a DML statement.
	ui.typeText("/")
	ui.waitFor("type to filter")
	ui.typeText("gadgets")
	ui.key(tcell.KeyEnter)
	ui.waitFor("sprocket")
	ui.typeText("e")
	ui.waitFor("SQL Editor")
	ui.key(tcell.KeyCtrlL)
	ui.typeText("INSERT INTO pgview_tuitest.gadgets VALUES (2, 'widget')")
	ui.key(tcell.KeyCtrlE)
	ui.waitFor("● INSERT")

	// Esc in the picker keeps the session as it was.
	ui.key(tcell.KeyCtrlN)
	ui.waitFor("Connections")
	ui.key(tcell.KeyEscape)
	ui.waitFor("SQL Result")

	ui.key(tcell.KeyCtrlN)
	ui.waitFor("Connections")
	ui.key(tcell.KeyDown)
	login()
	ui.waitFor(user + "@template1")
	ui.waitFor("AUDIT")
	ui.waitFor("no tables found")
	ui.waitGone("● INSERT") // the last statement belongs to the other database

	app.tv.QueueUpdate(func() {
		if app.curTable != "" || app.lastSQL != "" || app.exportSQL != "" {
			t.Errorf("state kept from the previous connection: %q %q %q", app.curTable, app.lastSQL, app.exportSQL)
		}
		if len(app.auditSummaries) != 1 || app.auditSummaries[0].dmlCount != 1 {
			t.Errorf("audit summaries = %+v, want one with 1 DML statement", app.auditSummaries)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := first.Query("SELECT 1"); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the previous connection is still open")
		}
	}

	ui.typeText(":")
	ui.typeText("nonsense")
	ui.key(tcell.KeyEnter)
	ui.waitFor("Unknown command: nonsense")
	ui.typeText(":connect")
	ui.key(tcell.KeyEnter)
	ui.waitFor("second")
	login()
	ui.waitFor("gadgets")

	// A failed login leaves the current connection usable.
	ui.key(tcell.KeyCtrlN)
	ui.waitFor("Connections")
	ui.typeText("e") // point "first" at a role that does not exist
	ui.waitFor("Edit connection")
	for range 4 {
		ui.key(tcell.KeyTab)
	}
	ui.typeText("_missing")
	ui.key(tcell.KeyCtrlS)
	ui.waitGone("Edit connection")
	login()
	ui.waitFor("failed to connect")
	ui.key(tcell.KeyEscape)
	ui.waitFor("gadgets")
	ui.typeText("r")
	ui.waitFor("gadgets")

	app.tv.Stop()
	ui.waitStopped()
	app.finishAudit()
	defer app.client.Close()
	if len(app.auditSummaries) != 3 {
		t.Fatalf("got %d audit sessions, want 3", len(app.auditSummaries))
	}
	restore, err := os.ReadFile(app.auditSummaries[0].restorePath)
	if err != nil || !strings.Contains(string(restore), "gadgets") {
		t.Errorf("restore file of the first session lacks the INSERT: %v\n%s", err, restore)
	}
}

// TestQueryTimeoutInApp covers the timeout of a saved connection, the export
// retry, and a write in audit mode whose row capture times out.
func TestQueryTimeoutInApp(t *testing.T) {
	host := cmp.Or(os.Getenv("PGHOST"), "localhost")
	port := cmp.Or(os.Getenv("PGPORT"), "5432")
	user := cmp.Or(os.Getenv("PGUSER"), "postgres")
	password := cmp.Or(os.Getenv("PGPASSWORD"), "postgres")
	dbname := cmp.Or(os.Getenv("PGDATABASE"), "pgview_test")

	setup, err := db.Connect(net.JoinHostPort(host, port), user, password, dbname, "disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = setup.Exec("DROP SCHEMA IF EXISTS pgview_timeouttest CASCADE")
		setup.Close()
	})
	for _, sql := range []string{
		"DROP SCHEMA IF EXISTS pgview_timeouttest CASCADE",
		"CREATE SCHEMA pgview_timeouttest",
		"CREATE TABLE pgview_timeouttest.items (id int PRIMARY KEY, label text)",
		"INSERT INTO pgview_timeouttest.items VALUES (1, 'before')",
		"CREATE SEQUENCE pgview_timeouttest.attempts",
	} {
		if _, err := setup.Exec(sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	scalar := func(sql string) string {
		t.Helper()
		r, err := setup.Query(sql)
		if err != nil {
			t.Fatal(err)
		}
		return r.Rows[0][0]
	}

	home := t.TempDir()
	setTestHome(t, home)
	portNumber, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.AddConnection(filepath.Join(home, ".pgview", "connections.json"), config.Connection{
		Name: "strict", Host: host, Port: portNumber, DBName: dbname, User: user, SSLMode: "disable", QueryTimeout: "1s",
	}); err != nil {
		t.Fatal(err)
	}

	app := newApp(nil, "test", Config{QueryTimeout: time.Minute}, true)
	ui := startUI(t, app)
	ui.waitFor("strict")
	ui.key(tcell.KeyEnter)
	ui.waitFor("password for")
	ui.typeText(password)
	ui.key(tcell.KeyEnter)
	ui.waitFor("items")

	// nextval is not rolled back, so only the first attempt is slow.
	out := filepath.Join(home, "out.csv")
	export := func(sql string) {
		app.tv.QueueUpdateDraw(func() {
			app.exportSQL = sql
			app.doExport("csv", out)
		})
	}
	export("SELECT CASE WHEN nextval('pgview_timeouttest.attempts') = 1 THEN pg_sleep(30)::text ELSE 'second try' END AS v")
	ui.waitFor("Exported 1 rows")
	if data, err := os.ReadFile(out); err != nil || !strings.Contains(string(data), "second try") {
		t.Errorf("export = %q, %v", data, err)
	}

	// Gives up after the second attempt, without writing a file.
	out = filepath.Join(home, "never.csv")
	export("SELECT nextval('pgview_timeouttest.attempts'), pg_sleep(30)")
	ui.waitFor("retrying once")
	ui.waitFor("query timeout (1s)")
	if got := scalar("SELECT last_value FROM pgview_timeouttest.attempts"); got != "4" {
		t.Errorf("attempts = %s, want 4 (two per export)", got)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("a failed export must not leave a file")
	}

	app.tv.QueueUpdateDraw(func() {
		app.curTable = "pgview_timeouttest.items"
		app.doRunSQL("UPDATE pgview_timeouttest.items SET label = 'after' WHERE pg_sleep(30) IS NOT NULL", "UPDATE")
	})
	ui.waitFor("UPDATE not run")
	if got := scalar("SELECT label FROM pgview_timeouttest.items"); got != "before" {
		t.Errorf("label = %q, the timed-out UPDATE was applied", got)
	}
	// The aborted transaction must be closed, and the next write must work.
	app.tv.QueueUpdateDraw(func() {
		app.doRunSQL("UPDATE pgview_timeouttest.items SET label = 'after' WHERE id = 1", "UPDATE")
	})
	if got := scalar("SELECT label FROM pgview_timeouttest.items"); got != "after" {
		t.Errorf("label = %q, want after", got)
	}

	app.tv.Stop()
	ui.waitStopped()
	app.finishAudit()
	defer app.client.Close()
	restore, err := os.ReadFile(app.auditSummaries[0].restorePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(restore), "pg_sleep") || !strings.Contains(string(restore), "before") {
		t.Errorf("restore file must only cover the applied UPDATE:\n%s", restore)
	}
}
