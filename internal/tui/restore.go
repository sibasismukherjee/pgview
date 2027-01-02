package tui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/db"
)

// maxCapturedRows limits how many original rows are read before a write.
const maxCapturedRows = 1000

// restorePlan says how to undo one INSERT, UPDATE, or DELETE.
type restorePlan struct {
	st   dmlStatement
	kind string
	rel  *relation
	// columns are the columns that an UPDATE sets.
	columns []string
	// saved holds the original rows. It is filled just before the write.
	saved *snapshot
}

// planRestore finds out which table a statement changes and how to undo the
// change. The error says why it cannot be undone; the plan may then still name
// the table.
func planRestore(s *db.Session, stmt sqlStatement) (*restorePlan, error) {
	switch {
	case stmt.kind != "INSERT" && stmt.kind != "UPDATE" && stmt.kind != "DELETE":
		if stmt.kind == kindTruncate || stmt.kind == "MERGE" {
			return nil, errors.New(stmt.kind + " is not supported")
		}
		return nil, errors.New("only INSERT, UPDATE, and DELETE are supported")
	case stmt.toks[0].is("EXPLAIN"):
		return nil, errors.New("EXPLAIN ANALYZE of a write is not supported")
	case stmt.toks[0].is("WITH"):
		return nil, errors.New("a write with a WITH clause is not supported")
	}
	st, ok := parseDML(stmt.text)
	switch {
	case !ok:
		return nil, errors.New("the statement could not be parsed")
	case st.upsert:
		return nil, errors.New("ON CONFLICT DO UPDATE is not supported")
	}
	rel, err := loadRelation(s, "to_regclass("+pgQuoteLiteral(st.table)+")")
	if err != nil {
		return nil, fmt.Errorf("reading the table definition failed: %w", err)
	}
	if rel == nil {
		return nil, fmt.Errorf("table %s was not found", st.table)
	}

	p := &restorePlan{st: st, kind: stmt.kind, rel: rel}
	if p.kind != "DELETE" && len(rel.PK) == 0 {
		return p, fmt.Errorf("%s has no primary key", rel.Name)
	}
	if p.kind == "UPDATE" {
		for _, c := range rel.Columns {
			if !slices.Contains(st.set, c.Name) {
				continue
			}
			if c.Generated != "" || c.Identity == "a" {
				return p, errors.New("it sets a generated column")
			}
			if slices.Contains(rel.PK, c.Name) {
				return p, errors.New("it changes the primary key")
			}
			p.columns = append(p.columns, c.Name)
		}
	}
	return p, nil
}

// literalList returns expressions that yield each column as a SQL literal.
// The server does the quoting, so every data type survives unchanged.
func literalList(cols []string) string {
	exprs := make([]string, len(cols))
	for i, c := range cols {
		exprs[i] = "quote_nullable(" + pgIdent(c) + "::text)"
	}
	return strings.Join(exprs, ", ")
}

// rowsToChange returns the FROM clause for the rows an UPDATE or DELETE will
// change.
func (p *restorePlan) rowsToChange() string {
	switch {
	case p.st.from != "" && p.st.where != "":
		return p.st.target + " WHERE EXISTS (SELECT 1 FROM " + p.st.from + " WHERE " + p.st.where + ")"
	case p.st.from != "":
		return p.st.target + " WHERE EXISTS (SELECT 1 FROM " + p.st.from + ")"
	case p.st.where != "":
		return p.st.target + " WHERE " + p.st.where
	}
	return p.st.target
}

// capture reads the rows that the statement will change, including those that
// it changes through foreign keys.
func (p *restorePlan) capture(s *db.Session) error {
	p.saved = newSnapshot(s, p.rel)
	if p.rel.Kind == "v" {
		p.saved.warn("%s is a view, so rows that change through foreign keys are not included", p.rel.Name)
	}
	if p.kind == "INSERT" {
		p.saved.warnTriggers(p.rel, p.kind)
		return nil
	}
	rows, err := p.saved.read(p.rel, p.rowsToChange())
	if err == nil {
		err = p.saved.change(p.rel, rows, p.kind == "DELETE", p.columns)
	}
	return err
}

// insertSQL returns the INSERT with the new primary keys as extra result
// columns; takeKeys removes them again.
func (p *restorePlan) insertSQL(query string) string {
	sep := " RETURNING "
	if p.st.hasReturning {
		sep = ", "
	}
	return query[:p.st.end] + sep + literalList(p.rel.PK)
}

func (p *restorePlan) takeKeys(result *db.QueryResult) []map[string]string {
	n := len(result.Columns) - len(p.rel.PK)
	keys := make([]map[string]string, len(result.Rows))
	for i, row := range result.Rows {
		keys[i] = rowMap(p.rel.PK, row[n:])
		result.Rows[i] = row[:n]
	}
	result.Columns, result.ColumnOIDs = result.Columns[:n], result.ColumnOIDs[:n]
	if n == 0 {
		result.Rows = nil
	}
	return keys
}

func rowMap(cols, vals []string) map[string]string {
	m := make(map[string]string, len(cols))
	for i, c := range cols {
		m[c] = vals[i]
	}
	return m
}

// execAudited runs the SQL text query and, in audit mode, logs it and records
// how to undo it. check can reject the number of changed rows, which rolls the
// write back; it is nil when every number is fine. It only runs for a single
// statement whose rows can be counted. warning says what the restore file does
// not cover, or is empty. There is one result per statement, with at most as
// many rows as the configuration allows.
func (app *App) execAudited(s *db.Session, query string, check func(rows int) error) (results []*db.QueryResult, warning string, err error) {
	stmts := splitSQL(query)
	var result *db.QueryResult // the one that stands for all
	audited := app.auditMode && app.auditLogger != nil && app.restoreLogger != nil
	single := len(stmts) == 1 && stmts[0].countable
	if !single {
		check = nil
	}

	var plan *restorePlan
	var planErr error
	kind := writeKind(stmts)
	if audited && kind != "" {
		if len(stmts) > 1 {
			planErr = errors.New("several statements were run at once")
		} else {
			plan, planErr = app.tryPlan(s, stmts[0])
		}
	}

	hadTransaction := s.InTransaction()
	var keys []map[string]string
	start := time.Now()
	run := func() error {
		sql := query
		if planErr == nil && plan != nil {
			switch err := plan.capture(s); {
			case errors.Is(err, errTooManyRows):
				planErr = err
			case err != nil:
				// The failed SELECT has aborted the transaction, so the write cannot run.
				return fmt.Errorf("%s not run, reading the original rows for the restore file failed: %w", kind, err)
			}
			if kind == "INSERT" {
				sql = plan.insertSQL(stmts[0].text)
			}
		}
		start = time.Now()
		limit := app.cfg.RowLimit
		if sql != query {
			limit = 0 // the restore file needs the keys of all rows
		}
		if results, err = s.QueryAll(sql, limit, len(stmts) == 1 && stmts[0].reads()); err != nil {
			return err
		}
		result = resultOf(results, kind)
		if sql != query {
			keys = plan.takeKeys(result)
		}
		if check != nil {
			return check(affectedRows(result.Tag))
		}
		return nil
	}
	if check != nil || (plan != nil && planErr == nil) {
		if err = inTransaction(s, run); err != nil {
			results, result = nil, nil
		}
	} else {
		err = run()
	}
	if !audited {
		return results, "", err
	}

	rec := audit.Record{Type: auditType(kind), SQL: query, Duration: time.Since(start), Rows: -1, Err: err}
	rec.Schema, rec.Table = statementTable(query)
	if plan != nil && plan.rel != nil {
		rec.Schema, rec.Table = plan.rel.Schema, plan.rel.Name
	}
	if result != nil {
		if rec.Rows = len(result.Rows); kind != "" {
			rec.Rows = affectedRows(result.Tag)
		}
	}
	if errors.Is(err, errNotConfirmed) {
		rec.Type, rec.Err, rec.AbortReason = audit.StmtAborted, nil, "user cancelled "+kind+" before the commit"
	}
	app.logAudit(rec)

	var undo func()
	if err == nil && kind != "" {
		undo, warning = app.undoEntry(query, kind, plan, planErr, keys)
	}
	app.recordUndo(s, stmts, result, err, hadTransaction, undo)
	return results, warning, err
}

// resultOf returns the result of the first statement of a kind, or the first one.
func resultOf(results []*db.QueryResult, kind string) *db.QueryResult {
	for _, r := range results {
		if kind != "" && strings.HasPrefix(r.Tag, kind) {
			return r
		}
	}
	return results[0]
}

// tryPlan is planRestore without an effect on the transaction of the user when
// a query fails.
func (app *App) tryPlan(s *db.Session, stmt sqlStatement) (plan *restorePlan, err error) {
	if !s.InTransaction() {
		return planRestore(s, stmt)
	}
	_ = inTransaction(s, func() error {
		plan, err = planRestore(s, stmt)
		return err
	})
	return plan, err
}

// undoEntry returns the function that writes the entry of the restore file for
// a successful write, and what the entry does not cover.
func (app *App) undoEntry(query, kind string, plan *restorePlan, planErr error, keys []map[string]string) (write func(), warning string) {
	log := app.restoreLogger
	var stmts []string
	summary := ""
	if planErr == nil {
		if kind == "INSERT" {
			// Later rows can refer to earlier ones.
			for _, key := range slices.Backward(keys) {
				stmts = append(stmts, audit.DeleteSQL(plan.rel.fq(), plan.rel.PK, key))
			}
			summary = fmt.Sprintf("primary key of %d inserted row(s)", len(keys))
		} else {
			stmts, planErr = plan.saved.statements()
			summary = plan.saved.summary(plan.rel)
		}
	}
	if planErr != nil {
		reason := planErr.Error()
		return func() { log.LogSkipped(query, reason) }, notUndoableText(reason)
	}
	if len(stmts) == 0 {
		return nil, ""
	}
	gaps := plan.saved.warnings
	if len(gaps) > 0 {
		warning = incompleteText(strings.Join(gaps, "; "))
	}
	return func() { log.LogUndo(query, summary, stmts, gaps) }, warning
}

// pendingUndo is an entry for the restore file that waits for the commit of the
// transaction of the user, or a savepoint between such entries.
type pendingUndo struct {
	savepoint string
	write     func()
}

// recordUndo follows the transaction of the user, so that the restore file only
// contains committed changes. undo writes the entry for the statements that
// just ran, or is nil.
func (app *App) recordUndo(s *db.Session, stmts []sqlStatement, result *db.QueryResult, err error, open bool, undo func()) {
	flush := func() {
		for _, p := range app.pending {
			if p.write != nil {
				p.write()
			}
		}
		app.pending = nil
	}
	if err != nil {
		if !s.InTransaction() {
			if len(app.pending) > 0 && s.Closed() {
				app.restoreLogger.LogSkipped("(transaction)", "the connection was lost, so its last transaction may or may not have been committed")
			}
			app.pending = nil // a failed COMMIT rolls back
		}
		if len(stmts) > 1 && slices.ContainsFunc(stmts, func(st sqlStatement) bool {
			command, _, _ := st.txCommand()
			return command == txCommit
		}) && writeKind(stmts) != "" {
			app.restoreLogger.LogSkipped(stmts[0].text+" …", "several statements failed part-way, and the ones before a COMMIT were applied")
		}
		return
	}
	savepointAt := func(name string) int {
		for i, p := range slices.Backward(app.pending) {
			if p.write == nil && p.savepoint == name {
				return i
			}
		}
		return -1
	}
	for _, st := range stmts {
		if st.kind != "" && undo != nil {
			if app.pending = append(app.pending, pendingUndo{write: undo}); !open {
				flush()
			}
			undo = nil // one entry for the whole text
		}
		switch command, name, chain := st.txCommand(); command {
		case txBegin:
			open = true
		case txCommit:
			if len(stmts) == 1 && result != nil && result.Tag == txRollback {
				app.pending = nil // the transaction had failed
			}
			flush()
			open = chain
		case txRollback:
			app.pending = nil
			open = chain
		case txSavepoint:
			app.pending = append(app.pending, pendingUndo{savepoint: name})
		case txRollbackTo:
			if i := savepointAt(name); i >= 0 {
				app.pending = app.pending[:i+1]
			}
		case txRelease:
			if i := savepointAt(name); i >= 0 {
				// Releases the savepoints after it, too.
				app.pending = append(app.pending[:i:i], slices.DeleteFunc(slices.Clone(app.pending[i:]), func(p pendingUndo) bool {
					return p.write == nil
				})...)
			}
		}
	}
	if !s.InTransaction() && len(app.pending) > 0 {
		app.restoreLogger.LogSkipped(stmts[len(stmts)-1].text, "pgview does not know whether the changes of this transaction were committed")
		app.pending = nil
	}
}

func auditType(kind string) audit.StmtType {
	switch kind {
	case "":
		return audit.StmtSelect
	case kindTruncate:
		return audit.StmtDDL
	}
	return audit.StmtType(kind)
}

// affectedRows reads the row count from a command tag such as "INSERT 0 3".
func affectedRows(tag string) int {
	n, err := strconv.Atoi(tag[strings.LastIndex(tag, " ")+1:])
	if err != nil {
		return -1
	}
	return n
}

// notUndoableText is the footer message for a change without restore SQL.
func notUndoableText(reason string) string {
	return "this change cannot be undone with the restore file: " + reason
}

// incompleteText is the footer message for a change that the restore SQL only
// covers in part.
func incompleteText(reason string) string {
	return "the restore file may not cover everything: " + reason
}
