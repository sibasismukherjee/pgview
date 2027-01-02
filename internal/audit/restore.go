package audit

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RestoreLogger writes the inverse DML for every write operation so that
// running the file (in reverse) restores the database to its pre-session state.
// All public methods are safe for concurrent use.
type RestoreLogger struct {
	mu        sync.Mutex
	f         *os.File
	sessionID string
	path      string
	undo      string // see UndoCommand
	seq       int
}

// Target says where the undo command connects to. It has no password: psql asks
// for it.
type Target struct {
	Host, User, DBName string
	Port               uint16
	SSLMode            string // empty for the default of psql
}

// NewRestoreLogger creates the restore SQL file paired with an audit session.
// sessionID must be the same value returned by the companion Logger.SessionID().
// dir is the directory to write into; if empty, ~/.pgview/sessions/ is used.
func NewRestoreLogger(target Target, sessionID, dir string) (*RestoreLogger, error) {
	var err error
	if dir == "" {
		dir, err = sessionsDir()
		if err != nil {
			return nil, err
		}
	} else if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	name := fmt.Sprintf("restore_%s_%s_%s.sql", sanitize(target.DBName), now.Format("20060102_150405"), sessionID)
	path := filepath.Join(dir, name)

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return nil, err
	}

	undo := undoCommand(runtime.GOOS, path, target)
	_, _ = fmt.Fprintf(f,
		"-- pgview restore log\n"+
			"-- Session  : %s\n"+
			"-- Database : %s @ %s\n"+
			"-- User     : %s\n"+
			"-- Generated: %s UTC\n"+
			"--\n"+
			"-- IMPORTANT: Execute statements in REVERSE ORDER to undo all changes:\n"+
			"--   %s\n"+
			"-- Or open this file in the pgview SQL editor and run from bottom to top.\n"+
			"--\n",
		sessionID, target.DBName, net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port))), target.User, now.Format("2006-01-02 15:04:05"), undo,
	)
	_ = f.Sync()
	return &RestoreLogger{f: f, sessionID: sessionID, path: path, undo: undo}, nil
}

// Path returns the absolute path of the restore SQL file.
func (r *RestoreLogger) Path() string { return r.path }

// UndoCommand returns the shell command that undoes the session.
func (r *RestoreLogger) UndoCommand() string { return r.undo }

// In the functions below, row maps column names to SQL literals. Every restore
// statement is written on one line, so that reversing the lines of the file
// reverses the statements.

// UpdateSQL returns an UPDATE that sets cols back to the values in row.
func UpdateSQL(fqTable string, pk, cols []string, row map[string]string) string {
	sets := make([]string, len(cols))
	for i, c := range cols {
		sets[i] = ident(c) + " = " + oneLineLiteral(row[c])
	}
	return fmt.Sprintf("UPDATE %s SET %s WHERE %s;", fqTable, strings.Join(sets, ", "), whereKey(pk, row))
}

// InsertSQL returns an INSERT for a deleted row. overriding is needed for a
// GENERATED ALWAYS identity column.
func InsertSQL(fqTable string, cols []string, overriding bool, row map[string]string) string {
	idents, vals := make([]string, len(cols)), make([]string, len(cols))
	for i, c := range cols {
		idents[i], vals[i] = ident(c), oneLineLiteral(row[c])
	}
	clause := ""
	if overriding {
		clause = " OVERRIDING SYSTEM VALUE"
	}
	return fmt.Sprintf("INSERT INTO %s (%s)%s VALUES (%s);",
		fqTable, strings.Join(idents, ", "), clause, strings.Join(vals, ", "))
}

// DeleteSQL returns a DELETE for an inserted row, given its primary key.
func DeleteSQL(fqTable string, pk []string, row map[string]string) string {
	return fmt.Sprintf("DELETE FROM %s WHERE %s;", fqTable, whereKey(pk, row))
}

// LogUndo writes the statements that undo origSQL. stmts is in the order in
// which they have to run; the file has them the other way round, because it is
// executed in reverse. gaps lists what the statements do not cover.
func (r *RestoreLogger) LogUndo(origSQL, captured string, stmts, gaps []string) {
	lines := slices.Clone(stmts)
	slices.Reverse(lines)
	for _, gap := range gaps {
		lines = append(lines, "-- WARNING: this may not undo everything: "+oneLine(gap))
	}
	r.write(origSQL, captured, lines)
}

// LogSkipped records a change that the restore file cannot undo, and why.
func (r *RestoreLogger) LogSkipped(origSQL, reason string) {
	r.write(origSQL, "nothing", []string{
		"-- WARNING: this change cannot be undone with this file: " + oneLine(reason),
	})
}

// Close flushes and closes the restore file.
func (r *RestoreLogger) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.f.Sync()
	_ = r.f.Close()
}

// ── private helpers ───────────────────────────────────────────────────────────

// write appends one block. Nothing is written for a statement without effect.
func (r *RestoreLogger) write(origSQL, captured string, stmts []string) {
	if len(stmts) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	_, _ = fmt.Fprintf(r.f,
		"-- ── [%s] stmt #%d ─────────────────────────────────────────────────────────\n"+
			"-- Original : %s\n"+
			"-- Captured : %s\n"+
			"%s\n\n",
		time.Now().UTC().Format("15:04:05"), r.seq, oneLine(origSQL), captured, strings.Join(stmts, "\n"))
	_ = r.f.Sync()
}

func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

// oneLineLiteral rewrites a literal from quote_nullable() that contains line
// breaks as an escape string: 'a⏎b' becomes E'a\nb'.
func oneLineLiteral(lit string) string {
	lit = strings.TrimSpace(lit)
	if !strings.ContainsAny(lit, "\r\n") {
		return lit
	}
	// Without the E prefix, the literal contains no backslashes.
	if !strings.HasPrefix(lit, "E") {
		lit = "E" + lit
	}
	return strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(lit)
}

// undoCommand reverses the lines of the restore file at path into psql. Either
// all statements take effect or none.
func undoCommand(goos, path string, target Target) string {
	reverse := "tac"
	if goos == "darwin" {
		reverse = "tail -r" // macOS has no tac
	}
	env := ""
	if target.SSLMode != "" {
		env = "PGSSLMODE=" + shellQuote(target.SSLMode) + " "
	}
	return fmt.Sprintf("%s %s | grep -v '^--' | %spsql -X -h %s -p %d -U %s -d %s -v ON_ERROR_STOP=1 --single-transaction -f -",
		reverse, shellQuote(path), env, shellQuote(target.Host), target.Port, shellQuote(target.User), shellQuote(target.DBName))
}

func shellQuote(s string) string {
	if s != "" && !strings.ContainsFunc(s, func(c rune) bool {
		return !strings.ContainsRune("/._-+:@%", c) && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z')
	}) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ident double-quotes an identifier, escaping embedded double-quotes.
func ident(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// whereKey builds the condition that finds a row by its primary key.
func whereKey(pk []string, row map[string]string) string {
	conds := make([]string, len(pk))
	for i, c := range pk {
		conds[i] = ident(c) + " = " + oneLineLiteral(row[c])
	}
	return strings.Join(conds, " AND ")
}
