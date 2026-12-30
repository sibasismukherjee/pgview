package tui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/db"
)

const pageSQLEditor = "sqleditor"

// templateItem is one row in the templates panel.
// Category headers have isHeader=true and sql="".
type templateItem struct {
	label    string
	sql      string
	isHeader bool
}

// buildSQLTemplates generates pre-filled SQL templates for a table using its columns.
// schema and table are unquoted identifiers; pkCol is the first primary key column name
// (unquoted). If cols is empty or schema/table are blank, generic placeholders are used.
func buildSQLTemplates(schema, table string, cols []columnInfo, pkCol string) []templateItem {
	// Quoted identifiers for SQL generation.
	fq := pgIdent(schema) + "." + pgIdent(table)
	if schema == "" || table == "" {
		fq = "schema.table"
	}

	pk := pgIdent(pkCol)
	if pkCol == "" {
		pk = "id"
	}

	// Column name list for SELECT / INSERT / UPDATE.
	var colIdents []string
	for _, c := range cols {
		colIdents = append(colIdents, pgIdent(c.Name))
	}
	if len(colIdents) == 0 {
		colIdents = []string{"col1", "col2"}
	}

	colList := strings.Join(colIdents, ", ")

	// Non-PK columns (for UPDATE SET and INSERT).
	var nonPKIdents []string
	for _, c := range cols {
		if !strings.EqualFold(c.Name, pkCol) {
			nonPKIdents = append(nonPKIdents, pgIdent(c.Name))
		}
	}
	if len(nonPKIdents) == 0 {
		nonPKIdents = colIdents
	}

	// VALUES placeholders for INSERT.
	vals := make([]string, len(nonPKIdents))
	for i := range vals {
		vals[i] = "''"
	}
	valList := strings.Join(vals, ", ")

	// SET clause for UPDATE.
	setClauses := make([]string, len(nonPKIdents))
	for i, c := range nonPKIdents {
		setClauses[i] = c + " = ''"
	}
	setClause := strings.Join(setClauses, ",\n    ")

	// EXCLUDED SET for UPSERT.
	excludedClauses := make([]string, len(nonPKIdents))
	for i, c := range nonPKIdents {
		excludedClauses[i] = c + " = EXCLUDED." + c
	}
	excludedClause := strings.Join(excludedClauses, ",\n    ")

	// Index name and first non-PK column for CREATE INDEX.
	idxCol := nonPKIdents[0]
	idxColRaw := strings.Trim(idxCol, `"`)
	idxName := "idx_" + table + "_" + idxColRaw
	if table == "" {
		idxName = "idx_table_col1"
	}

	// Drop column: first non-PK.
	dropCol := nonPKIdents[0]

	return []templateItem{
		// ── Query ──────────────────────────────────────────────────────────
		{label: " ── Query ─────────────────", isHeader: true},
		{label: "  SELECT *", sql: fmt.Sprintf("SELECT *\nFROM %s\nLIMIT 100", fq)},
		{label: "  SELECT cols", sql: fmt.Sprintf("SELECT %s\nFROM %s", colList, fq)},
		{label: "  SELECT WHERE", sql: fmt.Sprintf("SELECT *\nFROM %s\nWHERE %s = ", fq, pk)},
		{label: "  COUNT", sql: fmt.Sprintf("SELECT COUNT(*)\nFROM %s", fq)},

		// ── Write ──────────────────────────────────────────────────────────
		{label: " ── Write ─────────────────", isHeader: true},
		{label: "  INSERT", sql: fmt.Sprintf(
			"INSERT INTO %s\n  (%s)\nVALUES\n  (%s)",
			fq, strings.Join(nonPKIdents, ", "), valList)},
		{label: "  UPDATE", sql: fmt.Sprintf(
			"UPDATE %s\nSET\n    %s\nWHERE %s = ",
			fq, setClause, pk)},
		{label: "  DELETE", sql: fmt.Sprintf("DELETE FROM %s\nWHERE %s = ", fq, pk)},
		{label: "  UPSERT", sql: fmt.Sprintf(
			"INSERT INTO %s\n  (%s)\nVALUES\n  (%s)\nON CONFLICT (%s) DO UPDATE\n  SET\n    %s",
			fq, strings.Join(nonPKIdents, ", "), valList, pk, excludedClause)},

		// ── DDL ────────────────────────────────────────────────────────────
		{label: " ── DDL ───────────────────", isHeader: true},
		{label: "  ADD COLUMN", sql: fmt.Sprintf(
			"ALTER TABLE %s\n  ADD COLUMN new_column text", fq)},
		{label: "  DROP COLUMN", sql: fmt.Sprintf(
			"ALTER TABLE %s\n  DROP COLUMN %s", fq, dropCol)},
		{label: "  CREATE INDEX", sql: fmt.Sprintf(
			"CREATE INDEX %s\n  ON %s (%s)", pgIdent(idxName), fq, idxCol)},
		{label: "  ANALYZE", sql: fmt.Sprintf("ANALYZE %s", fq)},
		{label: "  TRUNCATE", sql: fmt.Sprintf("TRUNCATE TABLE %s", fq)},
	}
}

// splitTable splits "schema.table" into its two parts.
// Returns ("public", s) when there is no dot.
func splitTable(s string) (schema, table string) {
	if parts := strings.SplitN(s, ".", 2); len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "public", s
}

// firstPK returns the first primary-key column name from a comma-separated pkCols
// string (as returned by TableInfo). Falls back to the first column name, then "id".
func firstPK(pkCols string, cols []columnInfo) string {
	if pkCols != "" {
		return strings.TrimSpace(strings.SplitN(pkCols, ",", 2)[0])
	}
	if len(cols) > 0 {
		return cols[0].Name
	}
	return "id"
}

// sqlPreview returns a single-line truncated preview of a SQL string.
func sqlPreview(sql string, maxLen int) string {
	s := strings.Join(strings.Fields(sql), " ")
	if len(s) > maxLen {
		return s[:maxLen-1] + "…"
	}
	return s
}

// openSQL shows a full-screen SQL editor pre-filled with sql.
// Ctrl+E runs the query; Ctrl+R toggles the history panel; Esc cancels; Tab accepts the inline completion hint.
func (app *App) openSQL(sql string) {
	editor := tview.NewTextArea().
		SetText(sql, false).
		SetPlaceholder("-- Enter SQL here…")
	editor.SetBackgroundColor(tcell.ColorDefault)
	editor.SetTextStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite))
	editor.SetBorderPadding(0, 0, 1, 1)

	// ── Templates panel ───────────────────────────────────────────────────
	templatesTable := tview.NewTable().
		SetSelectable(true, false).
		SetFixed(1, 0)
	templatesTable.SetBackgroundColor(tcell.ColorDefault)
	templatesTable.SetSelectedStyle(tcell.StyleDefault.Reverse(true))
	templatesTable.SetCell(0, 0,
		tview.NewTableCell(" Templates").
			SetTextColor(colPageTitle).
			SetSelectable(false))

	// Build templates from current table's columns.
	schema, table := splitTable(app.curTable)
	// fetchColumns is defined below; call after its definition.

	// ── History panel ─────────────────────────────────────────────────────
	historyTable := tview.NewTable().
		SetSelectable(true, false).
		SetFixed(1, 0)
	historyTable.SetBackgroundColor(tcell.ColorDefault)
	historyTable.SetSelectedStyle(tcell.StyleDefault.Reverse(true))

	historyTable.SetCell(0, 0,
		tview.NewTableCell(" History").
			SetTextColor(colPageTitle).
			SetSelectable(false))
	if len(app.sqlHistory) == 0 {
		historyTable.SetCell(1, 0,
			tview.NewTableCell("  (empty)").
				SetTextColor(colMuted).
				SetSelectable(false))
	} else {
		for i, q := range app.sqlHistory {
			historyTable.SetCell(i+1, 0,
				tview.NewTableCell(" "+sqlPreview(q, 30)).
					SetTextColor(tcell.ColorWhite))
		}
	}

	leftPanel := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(templatesTable, 0, 2, false).
		AddItem(historyTable, 0, 1, false)

	splitFlex := tview.NewFlex().
		AddItem(leftPanel, 36, 0, false).
		AddItem(editor, 0, 1, true)

	frame := tview.NewFrame(splitFlex).
		SetBorders(1, 1, 1, 1, 1, 1).
		AddText("[::b]SQL Editor[::-]  [grey]Ctrl+E[::-] run  [grey]Ctrl+R[::-] history  [grey]Esc[::-] cancel", true, tview.AlignLeft, colPageTitle)
	frame.SetBackgroundColor(tcell.ColorDefault)
	frame.SetBorderColor(colBorder)

	// Fetch all table names once; completion uses them without hitting the DB
	// on every keystroke.
	var tableNames []string
	if app.client != nil {
		if result, err := app.client.ListTables(); err == nil {
			for _, row := range result.Rows {
				if len(row) >= 2 {
					tableNames = append(tableNames, row[1])
					tableNames = append(tableNames, row[0]+"."+row[1])
				}
			}
		}
	}

	// columnCache avoids repeated DescribeTable calls for the same table while
	// the editor is open.
	columnCache := make(map[string][]columnInfo)

	fetchColumns := func(tbl string) []columnInfo {
		key := strings.ToLower(tbl)
		if cols, ok := columnCache[key]; ok {
			return cols
		}
		if app.client == nil {
			columnCache[key] = nil
			return nil
		}
		schema, table := "public", tbl
		if parts := strings.SplitN(tbl, ".", 2); len(parts) == 2 {
			schema, table = parts[0], parts[1]
		}
		result, err := app.client.DescribeTable(schema, table)
		if err != nil || result == nil {
			columnCache[key] = nil
			return nil
		}
		cols := make([]columnInfo, 0, len(result.Rows))
		for _, row := range result.Rows {
			if len(row) >= 2 {
				col := columnInfo{Name: row[0], DataType: row[1]}
				if len(row) >= 6 {
					col.UdtName = row[5] // udt_name: "_text", "_jsonb", etc. for arrays
				}
				cols = append(cols, col)
			}
		}
		columnCache[key] = cols
		return cols
	}

	// Populate templates now that fetchColumns is available.
	// The input capture is set later, after updateHint is defined.
	tplCols := fetchColumns(app.curTable)
	var tplPKCols string
	if app.client != nil && table != "" {
		_, tplPKCols, _ = app.client.TableInfo(schema, table)
	}
	tplItems := buildSQLTemplates(schema, table, tplCols, firstPK(tplPKCols, tplCols))
	for i, item := range tplItems {
		cell := tview.NewTableCell(item.label)
		if item.isHeader {
			cell.SetTextColor(colMuted).SetSelectable(false)
		} else {
			cell.SetTextColor(tcell.ColorWhite)
		}
		templatesTable.SetCell(i+1, 0, cell)
	}

	// computeCompletion derives word, wordStart, and completion from text + cursor.
	computeCompletion := func(text string, pos int) (word string, wordStart int, completion string) {
		word, wordStart = wordAtCursor(text, pos)
		clause := detectClause(text[:pos])
		prevToken := prevTokenAtCursor(text, wordStart)

		fromTables := extractTables(text)
		var allColumns []columnInfo
		for _, tbl := range fromTables {
			allColumns = append(allColumns, fetchColumns(tbl)...)
		}

		completion = contextualCompletion(word, clause, tableNames, allColumns, prevToken)
		return
	}

	// hintCompletion is the suggestion currently shown in the footer.
	// The Tab handler reads it; updateHint writes it.
	var hintCompletion string

	// updateHint recomputes the best completion for the word at the cursor
	// and shows it in the footer. Called on every text change.
	updateHint := func() {
		text := editor.GetText()
		r, c, _, _ := editor.GetCursor()
		pos := cursorByteOffset(text, r, c)

		word, _, completion := computeCompletion(text, pos)
		hintCompletion = completion
		if completion == "" {
			app.setFooter("")
			return
		}
		// Show the typed prefix dimmed and the completion suffix in white.
		suffix := completion[len(word):]
		app.setFooter(fmt.Sprintf(" [#6a6a6a]%s[white]%s[-]", word, suffix))
	}

	editor.SetChangedFunc(updateHint)

	// ── Templates panel input capture ─────────────────────────────────────
	templatesTable.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			row, _ := templatesTable.GetSelection()
			idx := row - 1 // row 0 is the title header
			if idx >= 0 && idx < len(tplItems) && !tplItems[idx].isHeader && tplItems[idx].sql != "" {
				editor.SetText(tplItems[idx].sql, true)
				updateHint()
			}
			app.tv.SetFocus(editor)
			app.setTooltip(hotkeysSQL)
			return nil
		case tcell.KeyEscape:
			app.tv.SetFocus(editor)
			app.setTooltip(hotkeysSQL)
			return nil
		}
		return event
	})

	// ── History panel input capture ────────────────────────────────────────
	historyTable.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			row, _ := historyTable.GetSelection()
			idx := row - 1 // row 0 is the header
			if idx >= 0 && idx < len(app.sqlHistory) {
				editor.SetText(app.sqlHistory[idx], true)
				updateHint()
			}
			app.tv.SetFocus(editor)
			app.setTooltip(hotkeysSQL)
			return nil
		case tcell.KeyEscape:
			app.tv.SetFocus(editor)
			app.setTooltip(hotkeysSQL)
			return nil
		}
		return event
	})

	app.pages.AddPage(pageSQLEditor, frame, true, true)
	app.tv.SetFocus(editor)
	app.setHeader("SQL", "")
	app.setTooltip(hotkeysSQL)
	app.setFooter("")

	editor.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyCtrlE:
			query := strings.TrimSpace(editor.GetText())
			app.pages.RemovePage(pageSQLEditor)
			app.executeWithGuards(query)
			return nil
		case event.Key() == tcell.KeyEscape:
			app.pages.RemovePage(pageSQLEditor)
			dest := app.currentContentPage()
			app.switchPage(dest)
			if dest == pageTableList {
				app.setTooltip(hotkeysTableList)
			} else {
				app.setTooltip(hotkeysData)
			}
			return nil
		case event.Key() == tcell.KeyCtrlR:
			if len(app.sqlHistory) > 0 {
				app.tv.SetFocus(historyTable)
				app.setTooltip(hotkeysHistory)
			}
			return nil
		case event.Key() == tcell.KeyCtrlT:
			app.tv.SetFocus(templatesTable)
			app.setTooltip(hotkeysTemplates)
			return nil
		case event.Key() == tcell.KeyCtrlL:
			editor.SetText("", false)
			hintCompletion = ""
			app.setFooter("")
			return nil
		case event.Key() == tcell.KeyTab:
			// Recompute at Tab-press time so replacement is always correct
			// regardless of whether hintCompletion is stale.
			text := editor.GetText()
			r, c, _, _ := editor.GetCursor()
			pos := cursorByteOffset(text, r, c)
			word, start, completion := computeCompletion(text, pos)

			// Prefer the cached hint if it still matches the current word.
			if hintCompletion != "" && strings.HasPrefix(strings.ToUpper(hintCompletion), strings.ToUpper(word)) {
				completion = hintCompletion
			}
			if completion != "" {
				editor.Replace(start, pos, completion)
				hintCompletion = ""
				app.setFooter("")
			}
			return nil
		}
		return event
	})
}

// doRunSQL is the universal post-guard executor called by executeWithGuards (confirm.go).
// kind is "UPDATE", "DELETE", "INSERT", "TRUNCATE", or "" for reads.
func (app *App) doRunSQL(query, kind string) {
	if query == "" {
		app.switchPage(app.currentContentPage())
		return
	}
	// Prepend to history (no consecutive duplicates; cap at 50).
	if len(app.sqlHistory) == 0 || app.sqlHistory[0] != query {
		app.sqlHistory = append([]string{query}, app.sqlHistory...)
		if len(app.sqlHistory) > 50 {
			app.sqlHistory = app.sqlHistory[:50]
		}
	}
	app.lastSQL = query
	app.exportSQL = query
	app.setFooter("[#4ec9b0]Running…[-]")
	app.tv.ForceDraw()

	// ── Audit: pre-capture rows before UPDATE/DELETE (inside a transaction) ─
	// BEGIN before the SELECT so both the capture and the DML execute at the
	// same snapshot, guaranteeing the captured values match what was changed.
	var capturedRows []map[string]string
	var capturedCols []string
	var captureSkipped bool
	var captureErr error
	inTxn := false
	if app.auditMode && app.restoreLogger != nil && (kind == "UPDATE" || kind == "DELETE") {
		if _, txErr := app.client.Query("BEGIN"); txErr == nil {
			inTxn = true
		}
		capturedRows, capturedCols, captureErr = app.preCaptureRows(query, kind)
		if capturedRows == nil && captureErr == nil {
			captureSkipped = true
		}
	}

	// ── Audit: inject RETURNING for INSERT to capture the inserted PK ─────
	execQuery := query
	var insertPKCol string
	if app.auditMode && app.restoreLogger != nil && kind == "INSERT" && app.curTable != "" {
		parts := strings.SplitN(app.curTable, ".", 2)
		if len(parts) == 2 {
			_, pkCols, _ := app.client.TableInfo(parts[0], parts[1])
			insertPKCol = firstPK(pkCols, nil)
			if insertPKCol != "" && !strings.Contains(strings.ToUpper(query), "RETURNING") {
				execQuery = strings.TrimRight(strings.TrimSpace(query), ";") +
					" RETURNING " + pgIdent(insertPKCol)
			}
		}
	}

	// ── Execute ───────────────────────────────────────────────────────────
	start := time.Now()
	var result *db.QueryResult
	var err error
	if captureErr != nil {
		// The failed SELECT has aborted the transaction, so the write cannot run.
		err = fmt.Errorf("%s not run, reading the original rows for the restore file failed: %w", kind, captureErr)
	} else {
		result, err = app.client.Query(execQuery)
	}
	dur := time.Since(start)

	// Commit or roll back the pre-capture transaction.
	if inTxn {
		if err != nil {
			_, _ = app.client.Query("ROLLBACK")
		} else if _, commitErr := app.client.Query("COMMIT"); commitErr != nil {
			err = commitErr
			result = nil
		}
	}

	// ── Audit log ─────────────────────────────────────────────────────────
	if app.auditMode {
		schema, table := splitTable(app.curTable)
		rows := -1
		if result != nil && kind == "" {
			rows = len(result.Rows)
		}
		stmtType := audit.StmtSelect
		switch kind {
		case "UPDATE":
			stmtType = audit.StmtUpdate
		case "DELETE":
			stmtType = audit.StmtDelete
		case "INSERT":
			stmtType = audit.StmtInsert
		case "TRUNCATE":
			stmtType = audit.StmtDDL
		}
		app.logAudit(audit.Record{
			Type:     stmtType,
			Schema:   schema,
			Table:    table,
			SQL:      query,
			Duration: dur,
			Rows:     rows,
			Err:      err,
		})
	}

	// ── Restore log ───────────────────────────────────────────────────────
	if app.auditMode && app.restoreLogger != nil && err == nil && app.curTable != "" {
		parts := strings.SplitN(app.curTable, ".", 2)
		if len(parts) == 2 {
			fqTable := pgIdent(parts[0]) + "." + pgIdent(parts[1])
			switch kind {
			case "UPDATE":
				if captureSkipped {
					app.restoreLogger.LogSkipped(query, app.estimateDMLRows(query))
				} else {
					_, pkCols, _ := app.client.TableInfo(parts[0], parts[1])
					pkCol := firstPK(pkCols, nil)
					app.restoreLogger.LogUpdate(fqTable, query, pkCol, capturedCols, capturedRows)
				}
			case "DELETE":
				if captureSkipped {
					app.restoreLogger.LogSkipped(query, app.estimateDMLRows(query))
				} else {
					app.restoreLogger.LogDelete(fqTable, query, capturedCols, capturedRows)
				}
			case "INSERT":
				if insertPKCol != "" && result != nil && len(result.Rows) > 0 && len(result.Rows[0]) > 0 {
					app.restoreLogger.LogInsert(fqTable, insertPKCol, result.Rows[0][0], query)
				}
			}
		}
	}

	app.showSQLResult(result, err)

	// Persist DML summary in the lastDMLBar for all views.
	if kind != "" {
		tag := ""
		if result != nil {
			tag = result.Tag
		}
		app.setLastDML(kind, query, tag, err)
	}

	// Show a status-bar warning when pre-capture was skipped (too many rows or
	// complex statement) so the operator knows restore SQL is incomplete.
	if captureSkipped && app.auditMode {
		app.setFooter("[#dcdcaa][AUDIT] restore capture skipped — too many rows or complex statement[-]")
	}
}

// logAbortedDML is called by the confirm modal's onAbort callback.
func (app *App) logAbortedDML(kind, query string) {
	schema, table := splitTable(app.curTable)
	app.logAudit(audit.Record{
		Type:        audit.StmtAborted,
		Schema:      schema,
		Table:       table,
		SQL:         query,
		Rows:        -1,
		AbortReason: "user cancelled " + kind + " at confirmation prompt",
	})
}

// preCaptureRows runs a SELECT to fetch the rows that will be affected by an
// UPDATE or DELETE, so the restore logger can generate inverse statements.
// Returns nil rows if the query cannot be parsed or the row count exceeds 1000.
func (app *App) preCaptureRows(query, kind string) (rows []map[string]string, cols []string, err error) {
	selectSQL, ok := buildPreCaptureSelect(kind, query)
	if !ok || app.client == nil {
		return nil, nil, nil
	}
	result, err := app.client.Query(selectSQL)
	if err != nil {
		return nil, nil, err
	}
	if len(result.Rows) > 1000 {
		return nil, nil, nil // too many — caller logs as skipped
	}
	cols = result.Columns
	rows = make([]map[string]string, len(result.Rows))
	for i, row := range result.Rows {
		m := make(map[string]string, len(cols))
		for j, col := range cols {
			if j < len(row) {
				m[col] = row[j]
			}
		}
		rows[i] = m
	}
	return rows, cols, nil
}

// buildPreCaptureSelect converts an UPDATE or DELETE into an equivalent SELECT
// over the same table and WHERE clause, LIMIT 1001.
// Returns ("", false) when the query cannot be parsed with simple heuristics.
var (
	reUpdateTable = regexp.MustCompile(`(?i)^UPDATE\s+(\S+)\s+SET\s`)
	reDeleteTable = regexp.MustCompile(`(?i)^DELETE\s+FROM\s+(\S+)\s`)
	// reWhere matches any whitespace before/after WHERE so multi-line queries
	// (newlines from the editor or templates) are handled correctly.
	reWhere = regexp.MustCompile(`(?i)\s+WHERE\s+`)
)

func buildPreCaptureSelect(kind, query string) (string, bool) {
	q := strings.TrimSpace(query)
	upper := strings.ToUpper(q)

	// Find the last WHERE keyword, tolerating spaces, tabs, and newlines around
	// it. strings.LastIndex(upper, " WHERE ") misses "\nWHERE " from multi-line
	// editor input, causing the restore capture to be silently skipped.
	locs := reWhere.FindAllStringIndex(upper, -1)
	if len(locs) == 0 {
		return "", false
	}
	last := locs[len(locs)-1]
	whereClause := strings.TrimSpace(q[last[1]:])

	var table string
	switch kind {
	case "UPDATE":
		m := reUpdateTable.FindStringSubmatch(q)
		if len(m) < 2 {
			return "", false
		}
		table = m[1]
	case "DELETE":
		m := reDeleteTable.FindStringSubmatch(q)
		if len(m) < 2 {
			return "", false
		}
		table = m[1]
	default:
		return "", false
	}
	return fmt.Sprintf("SELECT * FROM %s WHERE %s LIMIT 1001", table, whereClause), true
}

// sqlBarText formats a SQL string for display in the SQL bar panel above the
// results table. The query is shown with a dim ▸ leader; each line is indented
// after the first.
func sqlBarText(sql string) string {
	lines := strings.Split(strings.TrimSpace(sql), "\n")
	var sb strings.Builder
	sb.WriteString("\n") // top padding
	for i, line := range lines {
		if i == 0 {
			fmt.Fprintf(&sb, " [#6a6a6a]▸[-]  [#9cdcfe]%s[-]", tview.Escape(strings.TrimSpace(line)))
		} else {
			fmt.Fprintf(&sb, "\n    [#9cdcfe]%s[-]", tview.Escape(strings.TrimSpace(line)))
		}
	}
	return sb.String()
}

// sqlBarHeight returns the number of terminal rows to allocate for the SQL bar.
func sqlBarHeight(sql string) int {
	n := strings.Count(strings.TrimSpace(sql), "\n") + 1 // content lines
	h := n + 1                                           // +1 for top padding
	if h > 5 {
		h = 5
	}
	return h
}

// showSQLResult renders query output in the data widget.
func (app *App) showSQLResult(result *db.QueryResult, err error) {
	app.ensureDataPage()

	t := app.dataWidget
	t.Clear()

	// Show the SQL that produced this result in the bar above the table.
	app.sqlBarView.SetText(sqlBarText(app.lastSQL))
	app.dataPageFlex.ResizeItem(app.sqlBarView, sqlBarHeight(app.lastSQL), 0)

	if err != nil {
		t.SetCell(0, 0, errCell(fmt.Sprintf("error: %v", err)))
		app.setHeader("SQL Result", "[#f44747]error[-]")
		app.switchPage(pageData)
		app.setTooltip(hotkeysData)
		app.setFooter("")
		return
	}

	for col, name := range result.Columns {
		cell := tview.NewTableCell(fmt.Sprintf(" [::b]%s[::-]", name)).
			SetTextColor(colColHeaderFg).
			SetBackgroundColor(tcell.ColorDefault).
			SetSelectable(false).
			SetExpansion(1)
		t.SetCell(0, col, cell)
	}
	for row, r := range result.Rows {
		for col, v := range r {
			var oid uint32
			if col < len(result.ColumnOIDs) {
				oid = result.ColumnOIDs[col]
			}
			t.SetCell(row+1, col, typedCell(v, oid).SetReference(v))
		}
	}
	if len(result.Rows) == 0 {
		tag := result.Tag
		if tag == "" {
			tag = "0 rows"
		}
		t.SetCell(1, 0, tview.NewTableCell(" "+tag).SetTextColor(colOK).SetSelectable(false))
	}

	app.setHeader("SQL Result", "")
	app.setInfoStats(fmt.Sprintf("[#c8daf0]%d rows[-]", len(result.Rows)))
	app.switchPage(pageData)
	app.setTooltip(hotkeysData)
	app.setFooter("")
	t.ScrollToBeginning()
}

// currentContentPage returns the best page to return to after the SQL editor closes.
func (app *App) currentContentPage() string {
	if app.curTable != "" {
		return pageData
	}
	return pageTableList
}
