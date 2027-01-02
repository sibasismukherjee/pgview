package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
// schema, table, and pk (the primary key columns) are unquoted identifiers. If cols
// is empty or schema/table are blank, generic placeholders are used.
func buildSQLTemplates(schema, table string, cols []columnInfo, pk []string) []templateItem {
	// Quoted identifiers for SQL generation.
	fq := pgIdent(schema) + "." + pgIdent(table)
	if schema == "" || table == "" {
		fq = "schema.table"
	}
	if len(cols) == 0 {
		cols = []columnInfo{{Name: "col1"}, {Name: "col2"}}
	}
	isPK := func(c columnInfo) bool { return slices.Contains(pk, c.Name) }
	idents := func(cols []columnInfo) []string {
		names := make([]string, len(cols))
		for i, c := range cols {
			names[i] = pgIdent(c.Name)
		}
		return names
	}
	// without returns the columns for which drop is false.
	without := func(drop func(columnInfo) bool) []columnInfo {
		return slices.DeleteFunc(slices.Clone(cols), drop)
	}
	values := func(cols []columnInfo) string {
		vals := make([]string, len(cols))
		for i, c := range cols {
			if vals[i] = "''"; c.Default {
				vals[i] = "DEFAULT"
			}
		}
		return strings.Join(vals, ", ")
	}
	assignments := func(cols []columnInfo, value func(ident string) string) string {
		sets := make([]string, len(cols))
		for i, name := range idents(cols) {
			sets[i] = name + " = " + value(name)
		}
		return strings.Join(sets, ",\n    ")
	}

	// Without a primary key, the first column stands in for it. That can match
	// several rows, so the write templates say so.
	key, warning := pk, ""
	if len(key) == 0 {
		key = []string{cols[0].Name}
		warning = "-- no primary key: check which rows this matches\n"
	}
	conds := make([]string, len(key))
	for i, name := range key {
		conds[i] = pgIdent(name) + " = "
	}
	where := strings.Join(conds, "\n  AND ")

	settable := without(func(c columnInfo) bool { return c.Always != "" || slices.Contains(key, c.Name) })
	if len(settable) == 0 {
		settable = without(func(c columnInfo) bool { return c.Always != "" })
	}
	if len(settable) == 0 {
		settable = cols
	}
	inserted := without(func(c columnInfo) bool { return c.FilledIn })
	insert := fmt.Sprintf("INSERT INTO %s\n  (%s)\nVALUES\n  (%s)",
		fq, strings.Join(idents(inserted), ", "), values(inserted))
	if len(inserted) == 0 {
		insert = fmt.Sprintf("INSERT INTO %s\nDEFAULT VALUES", fq)
	}

	// An UPSERT needs the key, also when the database usually fills it in.
	upserted := without(func(c columnInfo) bool { return c.Always == "GENERATED" || c.FilledIn && !isPK(c) })
	updated := slices.DeleteFunc(slices.Clone(upserted), isPK)
	overriding, conflict := "", "DO NOTHING"
	if slices.ContainsFunc(upserted, func(c columnInfo) bool { return c.Always == "IDENTITY" }) {
		overriding = "OVERRIDING SYSTEM VALUE\n"
	}
	for i, c := range upserted {
		upserted[i].Default = c.Default && !isPK(c)
	}
	if len(pk) > 0 {
		keyIdents := make([]string, len(pk))
		for i, name := range pk {
			keyIdents[i] = pgIdent(name)
		}
		conflict = "(" + strings.Join(keyIdents, ", ") + ") DO NOTHING"
		if len(updated) > 0 {
			conflict = fmt.Sprintf("(%s) DO UPDATE\n  SET\n    %s", strings.Join(keyIdents, ", "),
				assignments(updated, func(ident string) string { return "EXCLUDED." + ident }))
		}
	}

	// Index name and first non-PK column for CREATE INDEX and DROP COLUMN.
	other := settable[0].Name
	idxName := "idx_" + table + "_" + other
	if table == "" {
		idxName = "idx_table_col1"
	}

	return []templateItem{
		// ── Query ──────────────────────────────────────────────────────────
		{label: " ── Query ─────────────────", isHeader: true},
		{label: "  SELECT *", sql: fmt.Sprintf("SELECT *\nFROM %s\nLIMIT 100", fq)},
		{label: "  SELECT cols", sql: fmt.Sprintf("SELECT %s\nFROM %s", strings.Join(idents(cols), ", "), fq)},
		{label: "  SELECT WHERE", sql: fmt.Sprintf("SELECT *\nFROM %s\nWHERE %s", fq, where)},
		{label: "  COUNT", sql: fmt.Sprintf("SELECT COUNT(*)\nFROM %s", fq)},

		// ── Write ──────────────────────────────────────────────────────────
		{label: " ── Write ─────────────────", isHeader: true},
		{label: "  INSERT", sql: insert},
		{label: "  UPDATE", sql: fmt.Sprintf("%sUPDATE %s\nSET\n    %s\nWHERE %s",
			warning, fq, assignments(settable, func(string) string { return "''" }), where)},
		{label: "  DELETE", sql: fmt.Sprintf("%sDELETE FROM %s\nWHERE %s", warning, fq, where)},
		{label: "  UPSERT", sql: fmt.Sprintf("INSERT INTO %s\n  (%s)\n%sVALUES\n  (%s)\nON CONFLICT %s",
			fq, strings.Join(idents(upserted), ", "), overriding, values(upserted), conflict)},

		// ── DDL ────────────────────────────────────────────────────────────
		{label: " ── DDL ───────────────────", isHeader: true},
		{label: "  ADD COLUMN", sql: fmt.Sprintf(
			"ALTER TABLE %s\n  ADD COLUMN new_column text", fq)},
		{label: "  DROP COLUMN", sql: fmt.Sprintf(
			"ALTER TABLE %s\n  DROP COLUMN %s", fq, pgIdent(other))},
		{label: "  CREATE INDEX", sql: fmt.Sprintf(
			"CREATE INDEX %s\n  ON %s (%s)", pgIdent(idxName), fq, pgIdent(other))},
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

// sqlPreview returns a single-line truncated preview of a SQL string.
func sqlPreview(sql string, maxLen int) string {
	s := strings.Join(strings.Fields(sql), " ")
	if runes := []rune(s); len(runes) > maxLen {
		return string(runes[:maxLen-1]) + "…"
	}
	return s
}

// openSQL shows a full-screen SQL editor pre-filled with sql, or with the text
// that was left there before without running it.
// Ctrl+E runs the query; Ctrl+X explains it; Ctrl+S and Ctrl+P save and open
// bookmarks; Ctrl+R toggles the history panel; Esc closes; Tab accepts the inline completion hint.
func (app *App) openSQL(sql string) {
	from, _ := app.pages.GetFrontPage()
	focus := app.tv.GetFocus()
	restoreChrome := app.saveChrome()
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
				tview.NewTableCell(" "+tview.Escape(sqlPreview(q, 30))).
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
		AddText("[::b]SQL Editor[::-]  [grey]Ctrl+E[::-] run  [grey]Ctrl+R[::-] history  [grey]Esc[::-] close", true, tview.AlignLeft, colPageTitle)
	frame.SetBackgroundColor(tcell.ColorDefault)
	frame.SetBorderColor(colBorder)

	// Fetch all table names once; completion uses them without hitting the DB
	// on every keystroke.
	var tableNames []string         // as written in SQL
	schemaOf := map[string]string{} // for a table without schema
	if app.client != nil {
		if result, err := app.client.ListTables(); err == nil {
			for _, row := range result.Rows {
				if len(row) >= 2 {
					tableNames = append(tableNames, sqlName(row[1]), sqlName(row[0])+"."+sqlName(row[1]))
					if schemaOf[row[1]] == "" || row[0] == "public" {
						schemaOf[row[1]] = row[0]
					}
				}
			}
		}
	}

	// columnCache avoids repeated DescribeTable calls for the same table while
	// the editor is open.
	columnCache := make(map[string][]columnInfo)

	fetchColumns := func(tbl string) []columnInfo {
		if cols, ok := columnCache[tbl]; ok {
			return cols
		}
		if app.client == nil {
			return nil
		}
		schema, table := schemaOf[tbl], tbl
		if parts := strings.SplitN(tbl, ".", 2); schema == "" && len(parts) == 2 {
			schema, table = parts[0], parts[1]
		}
		var cols []columnInfo
		if result, err := app.client.DescribeTable(schema, table); err == nil {
			for _, row := range result.Rows {
				cols = append(cols, columnInfo{
					Name: row[0], DataType: row[1], UdtName: row[5], // udt_name: "_text", "_jsonb", etc. for arrays
					Default: row[4] != "", FilledIn: row[6] == "YES", Always: row[7],
				})
			}
		}
		columnCache[tbl] = cols
		return cols
	}

	// Populate templates now that fetchColumns is available.
	// The input capture is set later, after updateHint is defined.
	tplCols := fetchColumns(app.curTable)
	var tplPK []string
	if app.client != nil && app.curTable != "" {
		if info, err := app.client.TableInfo(schema, table); err == nil {
			tplPK = info.PK
		}
	}
	tplItems := buildSQLTemplates(schema, table, tplCols, tplPK)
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
		if len(fromTables) == 0 && app.curTable != "" {
			fromTables = []string{app.curTable}
		}
		var allColumns []columnInfo
		for _, tbl := range fromTables {
			allColumns = append(allColumns, fetchColumns(tbl)...)
		}

		completion = contextualCompletion(word, clause, tableNames, allColumns, prevToken)
		return
	}

	// The cursor as a byte offset. GetCursor counts screen cells, which differ
	// from bytes for most characters outside ASCII.
	cursor := func() int {
		_, _, pos := editor.GetSelection()
		return pos
	}

	// updateHint shows the best completion for the word at the cursor in the
	// footer.
	updateHint := func() {
		word, _, completion := computeCompletion(editor.GetText(), cursor())
		if completion == "" {
			app.setFooter("")
			return
		}
		// Show the typed prefix dimmed and the completion suffix in white.
		if len(completion) >= len(word) && strings.EqualFold(completion[:len(word)], word) {
			app.setFooter(fmt.Sprintf(" [#6a6a6a]%s[white]%s[-]", tview.Escape(word), tview.Escape(completion[len(word):])))
		} else { // the name gets quotes
			app.setFooter(" [white]" + tview.Escape(completion) + "[-]")
		}
	}

	// setText replaces the text in a way that Ctrl+Z can undo.
	setText := func(text string) {
		editor.Replace(0, len(editor.GetText()), text)
		updateHint()
	}

	// A change is reported before the cursor has moved, so wait for that.
	editor.SetMovedFunc(updateHint)

	// ── Templates panel input capture ─────────────────────────────────────
	templatesTable.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			row, _ := templatesTable.GetSelection()
			idx := row - 1 // row 0 is the title header
			if idx >= 0 && idx < len(tplItems) && !tplItems[idx].isHeader && tplItems[idx].sql != "" {
				setText(tplItems[idx].sql)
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
				setText(app.sqlHistory[idx])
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
	if app.sqlDraft != "" {
		setText(app.sqlDraft)
		app.setFooter("[#dcdcaa]This is your text from before, which has not run yet. Ctrl+L clears it[-]")
	}

	// leave closes the editor and keeps the text, unless nobody has changed it.
	leave := func() {
		app.sqlDraft = ""
		if text := editor.GetText(); text != sql && strings.TrimSpace(text) != "" {
			app.sqlDraft = text
		}
		app.pages.RemovePage(pageSQLEditor)
		app.switchPage(from)
		app.tv.SetFocus(focus)
		restoreChrome()
	}

	editor.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyCtrlE:
			query := strings.TrimSpace(editor.GetText())
			if query == "" {
				leave()
				return nil
			}
			app.executeWithGuards(query, false)
			return nil
		case event.Key() == tcell.KeyEscape:
			leave()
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
		case event.Key() == tcell.KeyCtrlX:
			app.showPlan(editor.GetText(), func() { app.tv.SetFocus(editor) })
			return nil
		case event.Key() == tcell.KeyCtrlS:
			app.saveBookmark(editor.GetText(), func() { app.tv.SetFocus(editor) })
			return nil
		case event.Key() == tcell.KeyCtrlP:
			app.showBookmarks(func(sql string) {
				setText(sql)
			}, func() { app.tv.SetFocus(editor) })
			return nil
		case event.Key() == tcell.KeyCtrlL:
			setText("")
			app.setFooter("")
			return nil
		case event.Key() == tcell.KeyTab:
			text, pos := editor.GetText(), cursor()
			if _, start, completion := computeCompletion(text, pos); completion != "" {
				editor.Replace(start, pos, completion)
				app.setFooter("")
			}
			return nil
		}
		return event
	})
}

// runSQL runs a query of the user in the background and shows the result. With
// guard, writes are confirmed first, see executeWithGuards.
func (app *App) runSQL(query string, guard, again bool) {
	// Prepend to history (no consecutive duplicates; cap at 50).
	if len(app.sqlHistory) == 0 || app.sqlHistory[0] != query {
		app.sqlHistory = append([]string{query}, app.sqlHistory...)
		if len(app.sqlHistory) > 50 {
			app.sqlHistory = app.sqlHistory[:50]
		}
	}

	stmts := splitSQL(query)
	kind := writeKind(stmts)

	var results []*db.QueryResult
	var warning string
	var err error
	asked := false // the user said no before anything ran
	app.runInBackground("Running", func(stop context.Context) {
		err = app.client.Exclusive(stop, func(s *db.Session) error {
			var check func(int) error
			if guard {
				var ok bool
				if check, ok = app.confirmWrite(s, query, stmts, again); !ok {
					asked = true
					app.logAbortedDML(kind, query)
					return errNotConfirmed
				}
			}
			var err error
			results, warning, err = app.execAudited(s, query, check)
			return err
		})
	}, func() {
		// Without a result, the editor stays open with the query.
		switch {
		case errors.Is(err, errNotConfirmed) && asked:
			app.setFooter("[#dcdcaa]DML cancelled, nothing was run[-]")
			return
		case errors.Is(err, errNotConfirmed):
			app.setFooter("[#dcdcaa]DML cancelled, its changes were rolled back[-]")
			return
		case errors.Is(err, db.ErrCancelled):
			app.setFooter("[#dcdcaa]Cancelled[-]")
			return
		}
		app.pages.RemovePage(pageSQLEditor)
		app.lastSQL, app.sqlDraft = query, ""
		app.showSQLResults(results, err)

		// Persist DML summary in the lastDMLBar for all views.
		if kind != "" && kind != kindDDL {
			tag := ""
			if err == nil {
				tag = resultOf(results, kind).Tag
			}
			app.setLastDML(kind, query, tag, err)
		}
		if warning != "" {
			app.auditWarning(warning)
		}
	})
}

// auditWarning says in the footer what the restore file does not cover.
func (app *App) auditWarning(text string) {
	app.setFooter("[#dcdcaa]● AUDIT: " + tview.Escape(text) + "[-]")
}

// logAbortedDML logs a write that the user did not confirm.
func (app *App) logAbortedDML(kind, query string) {
	schema, table := statementTable(query)
	app.logAudit(audit.Record{
		Type:        audit.StmtAborted,
		Schema:      schema,
		Table:       table,
		SQL:         query,
		Rows:        -1,
		AbortReason: "user cancelled " + kind + " at confirmation prompt",
	})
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

// showSQLResults shows the last result that has rows, or the error.
func (app *App) showSQLResults(results []*db.QueryResult, err error) {
	app.ensureDataPage()
	app.dataIsTable = false
	app.sqlResults, app.sqlResult = results, nil // what an export writes

	// Show the SQL that produced this result in the bar above the table.
	app.sqlBarView.SetText(sqlBarText(app.lastSQL))
	app.dataPageFlex.ResizeItem(app.sqlBarView, sqlBarHeight(app.lastSQL), 0)
	app.dataPageFlex.ResizeItem(app.chipsView, 0, 0)

	if err != nil {
		t := app.dataWidget
		t.Clear()
		t.SetCell(0, 0, errCell("error: "+tview.Escape(err.Error())))
		app.setHeader("SQL Result", "[#f44747]error[-]")
		app.switchPage(pageData)
		app.setTooltip(hotkeysData)
		app.setFooter("")
		return
	}

	shown := len(results) - 1
	for i, r := range results {
		if len(r.Rows) > 0 {
			shown = i
		}
	}
	app.switchPage(pageData)
	app.setTooltip(hotkeysData)
	app.showResult(shown)
}

// showResult shows one of the results in app.sqlResults.
func (app *App) showResult(i int) {
	result := app.sqlResults[i]
	app.sqlResult = result
	app.fillGrid(result)
	t := app.dataWidget
	if len(result.Rows) == 0 {
		tag := result.Tag
		if tag == "" {
			tag = "0 rows"
		}
		t.SetCell(1, 0, tview.NewTableCell(" "+tview.Escape(tag)).SetTextColor(colOK).SetSelectable(false))
	}

	subtitle, footer := "", ""
	if n := len(app.sqlResults); n > 1 {
		subtitle = fmt.Sprintf("result %d of %d", i+1, n)
		footer = fmt.Sprintf("[#6a6a6a]%d statements ran. Press %s or %s for the other results[-]", n, tview.Escape("["), "]")
	}
	stats := fmt.Sprintf("[#c8daf0]%d rows[-]", len(result.Rows))
	if result.Truncated {
		stats = fmt.Sprintf("[#dcdcaa]first %d rows, there are more[-]", len(result.Rows))
		footer = fmt.Sprintf("[#dcdcaa]Only the first %d rows are loaded: add a LIMIT, or change sql_row_limit in config.yml[-]", len(result.Rows))
	}
	app.setHeader("SQL Result", subtitle)
	app.setInfoStats(stats)
	app.setFooter(footer)
	t.ScrollToBeginning()
	app.selectCell(1, 0)
}

// switchResult shows the next or previous result when several statements ran.
func (app *App) switchResult(by int) {
	if app.dataIsTable || app.sqlResult == nil || len(app.sqlResults) < 2 {
		app.setFooter("[#dcdcaa]There is only one result[-]")
		return
	}
	i := slices.Index(app.sqlResults, app.sqlResult) + by
	if i >= 0 && i < len(app.sqlResults) {
		app.showResult(i)
	}
}
