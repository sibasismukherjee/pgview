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

// anyRows disables the row count check of execAudited.
const anyRows = -1

// restorePlan says how to undo one INSERT, UPDATE, or DELETE.
type restorePlan struct {
	kind    string
	st      dmlStatement
	schema  string // resolved through the search path
	table   string
	pk      []string // primary key columns
	columns []string // columns to restore
	// overriding is set when the table has a GENERATED ALWAYS identity column,
	// which only accepts explicit values with OVERRIDING SYSTEM VALUE.
	overriding bool
}

func (p *restorePlan) fqTable() string { return pgIdent(p.schema) + "." + pgIdent(p.table) }

// planRestore finds out which table query changes and how to undo the change.
// The error says why it cannot be undone.
func (app *App) planRestore(query, kind string) (*restorePlan, error) {
	if kind == "TRUNCATE" {
		return nil, errors.New("TRUNCATE is not supported")
	}
	st, ok := parseDML(query)
	switch {
	case !ok:
		return nil, errors.New("the statement could not be parsed")
	case st.multiple:
		return nil, errors.New("several statements were run at once")
	case st.upsert:
		return nil, errors.New("ON CONFLICT DO UPDATE is not supported")
	}

	p := &restorePlan{kind: kind, st: st}
	// attgenerated and attidentity do not exist on older servers, so they are
	// read through jsonb.
	r, err := app.client.Query(fmt.Sprintf(`
		SELECT n.nspname, c.relname, a.attname,
		       COALESCE(to_jsonb(a)->>'attidentity', ''),
		       COALESCE(to_jsonb(a)->>'attgenerated', ''),
		       COALESCE(a.attnum = ANY(i.indkey), false)
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		LEFT JOIN pg_index i ON i.indrelid = c.oid AND i.indisprimary
		WHERE c.oid = to_regclass(%s)
		ORDER BY a.attnum`, pgQuoteLiteral(st.table)))
	if err != nil {
		return nil, fmt.Errorf("reading the table definition failed: %w", err)
	}
	if len(r.Rows) == 0 {
		return nil, fmt.Errorf("table %s was not found", st.table)
	}
	p.schema, p.table = r.Rows[0][0], r.Rows[0][1]
	setsGenerated := false
	for _, row := range r.Rows {
		col, identity, generated, isPK := row[2], row[3], row[4], row[5] == "true"
		if isPK {
			p.pk = append(p.pk, col)
		}
		if kind == "UPDATE" && !slices.Contains(st.set, col) {
			continue
		}
		setsGenerated = setsGenerated || generated != "" || identity == "a"
		if generated != "" {
			continue
		}
		p.columns = append(p.columns, col)
		p.overriding = p.overriding || identity == "a"
	}

	if kind != "DELETE" && len(p.pk) == 0 {
		return p, fmt.Errorf("%s has no primary key", p.table)
	}
	if kind == "UPDATE" {
		if setsGenerated {
			return p, errors.New("it sets a generated column")
		}
		for _, col := range p.pk {
			if slices.Contains(st.set, col) {
				return p, errors.New("it changes the primary key")
			}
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

// captureColumns lists the columns to read before an UPDATE or DELETE.
func (p *restorePlan) captureColumns() []string {
	cols := slices.Clone(p.columns)
	if p.kind == "UPDATE" {
		cols = append(cols, p.pk...)
	}
	return cols
}

// captureSQL returns the query for the rows an UPDATE or DELETE will change.
func (p *restorePlan) captureSQL() string {
	sql := "SELECT " + literalList(p.captureColumns()) + " FROM " + p.st.target
	switch {
	case p.st.from != "" && p.st.where != "":
		sql += " WHERE EXISTS (SELECT 1 FROM " + p.st.from + " WHERE " + p.st.where + ")"
	case p.st.from != "":
		sql += " WHERE EXISTS (SELECT 1 FROM " + p.st.from + ")"
	case p.st.where != "":
		sql += " WHERE " + p.st.where
	}
	return sql + " LIMIT " + strconv.Itoa(maxCapturedRows+1)
}

// insertSQL returns the INSERT with the new primary keys as extra result
// columns; takeKeys removes them again.
func (p *restorePlan) insertSQL(query string) string {
	sep := " RETURNING "
	if p.st.hasReturning {
		sep = ", "
	}
	return query[:p.st.end] + sep + literalList(p.pk)
}

func (p *restorePlan) takeKeys(result *db.QueryResult) []map[string]string {
	n := len(result.Columns) - len(p.pk)
	keys := make([]map[string]string, len(result.Rows))
	for i, row := range result.Rows {
		keys[i] = rowMap(p.pk, row[n:])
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

// execAudited runs query and, in audit mode, logs it and records how to undo
// it. kind is "UPDATE", "DELETE", "INSERT", "TRUNCATE", or "" for the rest.
// notUndoable says why a successful change is missing from the restore file.
// An UPDATE that does not change exactly wantRows rows is rolled back, unless
// wantRows is anyRows.
func (app *App) execAudited(query, kind string, wantRows int) (result *db.QueryResult, notUndoable string, err error) {
	if !app.auditMode || app.auditLogger == nil || app.restoreLogger == nil {
		_, result, _, err = app.captureAndRun(nil, query, wantRows)
		return result, "", err
	}

	var plan *restorePlan
	var planErr error
	if kind != "" {
		plan, planErr = app.planRestore(query, kind)
	} else if changesDatabase(query) {
		planErr = errors.New("only INSERT, UPDATE, and DELETE are supported")
	}

	var rows []map[string]string
	start := time.Now()
	switch {
	case kind == "" || planErr != nil:
		_, result, start, err = app.captureAndRun(nil, query, wantRows)
	case kind == "INSERT":
		if result, err = app.client.Query(plan.insertSQL(query)); err == nil {
			rows = plan.takeKeys(result)
		}
	default:
		rows, result, start, err = app.captureAndRun(plan, query, wantRows)
		if len(rows) > maxCapturedRows {
			planErr = fmt.Errorf("it affects more than %d rows", maxCapturedRows)
		}
	}

	rec := audit.Record{Type: auditType(kind), SQL: query, Duration: time.Since(start), Rows: -1, Err: err}
	rec.Schema, rec.Table = statementTable(query)
	if plan != nil && plan.table != "" {
		rec.Schema, rec.Table = plan.schema, plan.table
	}
	if result != nil {
		if rec.Rows = len(result.Rows); kind != "" {
			rec.Rows = affectedRows(result.Tag)
		}
	}
	app.logAudit(rec)

	if err != nil {
		return result, "", err
	}
	if planErr != nil {
		app.restoreLogger.LogSkipped(query, planErr.Error())
		return result, planErr.Error(), nil
	}
	switch kind {
	case "UPDATE":
		app.restoreLogger.LogUpdate(plan.fqTable(), query, plan.pk, plan.columns, rows)
	case "DELETE":
		app.restoreLogger.LogDelete(plan.fqTable(), query, plan.columns, plan.overriding, rows)
	case "INSERT":
		app.restoreLogger.LogInsert(plan.fqTable(), query, plan.pk, rows)
	}
	return result, "", nil
}

// captureAndRun reads the original rows, runs the write, and checks the number
// of changed rows, all in one transaction. plan is nil when there is nothing to
// read; without a row count to check either, query runs on its own.
// started is when the write itself began.
func (app *App) captureAndRun(plan *restorePlan, query string, wantRows int) (rows []map[string]string, result *db.QueryResult, started time.Time, err error) {
	started = time.Now()
	if plan == nil && wantRows == anyRows {
		result, err = app.client.Query(query)
		return nil, result, started, err
	}
	if _, err = app.client.Query("BEGIN"); err != nil {
		return nil, nil, started, err
	}
	if plan != nil {
		rows, err = app.captureRows(plan)
	}
	if err == nil {
		started = time.Now()
		result, err = app.client.Query(query)
	}
	if err == nil && wantRows != anyRows {
		if n := affectedRows(result.Tag); n != wantRows {
			err = fmt.Errorf("rolled back, it would change %d rows instead of %d", n, wantRows)
		}
	}
	if err != nil {
		_, _ = app.client.Query("ROLLBACK")
		return nil, nil, started, err
	}
	if _, err = app.client.Query("COMMIT"); err != nil {
		return nil, nil, started, err
	}
	return rows, result, started, nil
}

func (app *App) captureRows(plan *restorePlan) ([]map[string]string, error) {
	captured, err := app.client.Query(plan.captureSQL())
	if err != nil {
		// The failed SELECT has aborted the transaction, so the write cannot run.
		return nil, fmt.Errorf("%s not run, reading the original rows for the restore file failed: %w", plan.kind, err)
	}
	cols := plan.captureColumns()
	rows := make([]map[string]string, len(captured.Rows))
	for i, row := range captured.Rows {
		rows[i] = rowMap(cols, row)
	}
	return rows, nil
}

func auditType(kind string) audit.StmtType {
	switch kind {
	case "UPDATE":
		return audit.StmtUpdate
	case "DELETE":
		return audit.StmtDelete
	case "INSERT":
		return audit.StmtInsert
	case "TRUNCATE":
		return audit.StmtDDL
	}
	return audit.StmtSelect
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
	return fmt.Sprintf("[#dcdcaa]● AUDIT: this change cannot be undone with the restore file: %s[-]", reason)
}
