package audit

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewLogger(t *testing.T) {
	l, err := NewLogger("testdb", "user", "localhost:5432", "0.4.1", "")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	defer os.Remove(l.Path())
	defer l.Close("")

	if l.SessionID() == "" {
		t.Error("expected non-empty session ID")
	}
	if !strings.Contains(l.Path(), "testdb") {
		t.Errorf("path %q should contain db name", l.Path())
	}
}

func TestLoggerLog(t *testing.T) {
	l, err := NewLogger("testdb", "user", "localhost:5432", "0.4.1", "")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	defer os.Remove(l.Path())
	defer l.Close("")

	if l.DMLCount() != 0 {
		t.Errorf("initial DMLCount: want 0, got %d", l.DMLCount())
	}

	l.Log(Record{Type: StmtSelect, Schema: "public", Table: "users",
		SQL: "SELECT 1", Duration: 5 * time.Millisecond, Rows: 1})
	l.Log(Record{Type: StmtUpdate, Schema: "public", Table: "users",
		SQL: "UPDATE users SET x=1 WHERE id=1", Duration: 10 * time.Millisecond, Rows: 1})
	l.Log(Record{Type: StmtDelete, Schema: "public", Table: "users",
		SQL: "DELETE FROM users WHERE id=2", Duration: 3 * time.Millisecond, Rows: 1})

	if l.DMLCount() != 2 {
		t.Errorf("DMLCount: want 2, got %d", l.DMLCount())
	}

	// Verify the file was written.
	data, err := os.ReadFile(l.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "SELECT") {
		t.Error("log file missing SELECT entry")
	}
	if !strings.Contains(content, "UPDATE") {
		t.Error("log file missing UPDATE entry")
	}
}

func TestLoggerClose(t *testing.T) {
	l, err := NewLogger("closetest", "user", "localhost:5432", "0.4.1", "")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	defer os.Remove(l.Path())

	l.Log(Record{Type: StmtInsert, SQL: "INSERT INTO t VALUES (1)", Rows: 1})
	l.Close("restore_closetest.sql")

	data, _ := os.ReadFile(l.Path())
	content := string(data)
	if !strings.Contains(content, "Session ended") {
		t.Error("footer missing 'Session ended'")
	}
	if !strings.Contains(content, "restore_closetest.sql") {
		t.Error("footer missing restore path")
	}
}

func TestNewRestoreLogger(t *testing.T) {
	rl, err := NewRestoreLogger(testTarget, "abcd1234", "")
	if err != nil {
		t.Fatalf("NewRestoreLogger: %v", err)
	}
	defer os.Remove(rl.Path())
	defer rl.Close()

	if !strings.Contains(rl.Path(), "restore_") {
		t.Errorf("path %q should start with restore_", rl.Path())
	}
}

func TestRestoreLoggerStatements(t *testing.T) {
	rl, err := NewRestoreLogger(testTarget, "test0001", t.TempDir())
	if err != nil {
		t.Fatalf("NewRestoreLogger: %v", err)
	}
	const fq = `"public"."t"`
	rl.LogUndo("UPDATE t\nSET note = 'x'", "2 original row(s)", []string{
		UpdateSQL(fq, []string{"a", "b"}, []string{"note"}, map[string]string{"a": "'1'", "b": "'2'", "note": "'it''s\nhere'"}),
		UpdateSQL(fq, []string{"a", "b"}, []string{"note"}, map[string]string{"a": "'1'", "b": "'3'", "note": "NULL"}),
	}, nil)
	rl.LogUndo("DELETE FROM t", "", []string{
		InsertSQL(fq, []string{"a", "note"}, true, map[string]string{"a": "'1'", "note": "''"}),
	}, []string{"trigger x on\nt"})
	rl.LogUndo("INSERT INTO t …", "", []string{DeleteSQL(fq, []string{"a"}, map[string]string{"a": "'7'"})}, nil)
	rl.LogSkipped("TRUNCATE t", "TRUNCATE is\nnot supported")
	rl.LogUndo("UPDATE t without effect", "", nil, nil)
	rl.Close()

	data, err := os.ReadFile(rl.Path())
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	var stmts []string
	for _, line := range strings.Split(content, "\n") {
		if line != "" && !strings.HasPrefix(line, "--") {
			stmts = append(stmts, line)
		}
	}
	want := []string{
		// The file is run in reverse, so the first statement comes last.
		`UPDATE "public"."t" SET "note" = NULL WHERE "a" = '1' AND "b" = '3';`,
		`UPDATE "public"."t" SET "note" = E'it''s\nhere' WHERE "a" = '1' AND "b" = '2';`,
		`INSERT INTO "public"."t" ("a", "note") OVERRIDING SYSTEM VALUE VALUES ('1', '');`,
		`DELETE FROM "public"."t" WHERE "a" = '7';`,
	}
	if !slices.Equal(stmts, want) {
		t.Errorf("statements:\n%s\nwant:\n%s", strings.Join(stmts, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(content, "cannot be undone with this file: TRUNCATE is not supported") {
		t.Error("the reason for a skipped change is missing")
	}
	if !strings.Contains(content, "may not undo everything: trigger x on t") {
		t.Error("the gap of an entry is missing")
	}
	if strings.Contains(content, "without effect") {
		t.Error("a statement without effect must not be recorded")
	}
	if !strings.Contains(content, rl.UndoCommand()) || !strings.Contains(rl.UndoCommand(), filepath.Base(rl.Path())) {
		t.Errorf("the header must contain the undo command for this file: %s", rl.UndoCommand())
	}
}

func TestOneLineLiteral(t *testing.T) {
	tests := []struct{ in, want string }{
		{"NULL", "NULL"},
		{"'plain'", "'plain'"},
		{"'a\r\nb'", `E'a\r\nb'`},
		{` E'c:\\dir'`, `E'c:\\dir'`}, // some servers add a leading space
		{"E'c:\\\\dir\nx'", `E'c:\\dir\nx'`},
	}
	for _, tc := range tests {
		if got := oneLineLiteral(tc.in); got != tc.want {
			t.Errorf("oneLineLiteral(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

var testTarget = Target{Host: "localhost", Port: 5432, User: "user", DBName: "testdb"}

func TestUndoCommand(t *testing.T) {
	const options = " -v ON_ERROR_STOP=1 --single-transaction -f -"
	tests := []struct {
		goos, path string
		target     Target
		want       string
	}{
		{"linux", "/home/me/restore_a.sql", testTarget,
			"tac /home/me/restore_a.sql | grep -v '^--' | psql -X -h localhost -p 5432 -U user -d testdb" + options},
		{"darwin", "/Users/me/my logs/it's.sql", Target{Host: "::1", Port: 6432, User: "a b", DBName: "my db", SSLMode: "verify-full"},
			`tail -r '/Users/me/my logs/it'\''s.sql' | grep -v '^--' | PGSSLMODE=verify-full psql -X -h ::1 -p 6432 -U 'a b' -d 'my db'` + options},
	}
	for _, tc := range tests {
		if got := undoCommand(tc.goos, tc.path, tc.target); got != tc.want {
			t.Errorf("got  %s\nwant %s", got, tc.want)
		}
	}
}

func TestCheckDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "logs")
	if err := CheckDir(dir); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("files left: %v, %v", left, err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckDir(filepath.Join(file, "sub")); err == nil {
		t.Error("no error for a directory below a file")
	}
}

func TestLoggerConcurrentWrites(t *testing.T) {
	l, err := NewLogger("concdb", "user", "localhost:5432", "0.4.1", "")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	defer os.Remove(l.Path())
	defer l.Close("")

	const goroutines = 20
	const stmtsEach = 10
	done := make(chan struct{}, goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			for i := 0; i < stmtsEach; i++ {
				l.Log(Record{Type: StmtSelect, SQL: "SELECT 1", Rows: 1})
			}
			done <- struct{}{}
		}()
	}
	for g := 0; g < goroutines; g++ {
		<-done
	}

	data, err := os.ReadFile(l.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	// Every line should end with a newline — no interleaved partial writes.
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	stmtLines := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "[") {
			stmtLines++
		}
	}
	want := goroutines * stmtsEach
	if stmtLines != want {
		t.Errorf("want %d statement lines, got %d", want, stmtLines)
	}
}

func TestIdent(t *testing.T) {
	for in, want := range map[string]string{"simple": `"simple"`, `has"quote`: `"has""quote"`} {
		if got := ident(in); got != want {
			t.Errorf("ident(%q) = %q, want %q", in, got, want)
		}
	}
}
