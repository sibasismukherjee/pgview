package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/audit"
)

// ensureDataPage creates dataWidget, sqlBarView, and dataPageFlex on first call
// and registers the flex container as pageData. Idempotent.
func (app *App) ensureDataPage() {
	if app.dataWidget != nil {
		return
	}
	app.dataWidget = tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false).
		SetFixed(1, 0)
	app.dataWidget.SetBackgroundColor(tcell.ColorDefault)
	app.dataWidget.SetSelectedStyle(tcell.StyleDefault.Reverse(true))

	app.sqlBarView = tview.NewTextView().
		SetDynamicColors(true).
		SetWordWrap(true).
		SetWrap(true)
	app.sqlBarView.SetBackgroundColor(tcell.ColorDefault)

	app.chipsView = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	app.chipsView.SetBackgroundColor(tcell.ColorDefault)

	app.dataPageFlex = tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(app.sqlBarView, 0, 0, false). // hidden until a SQL result is shown
		AddItem(app.chipsView, 0, 0, false).  // hidden without filters
		AddItem(app.dataWidget, 0, 1, true)

	app.pages.AddPage(pageData, app.dataPageFlex, true, false)

	app.dataWidget.SetSelectionChangedFunc(func(_, col int) {
		if col < 0 {
			return // a click outside the cells
		}
		app.dataCol = col
		app.markColumn()
	})
	app.dataWidget.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyEscape:
			app.resetGrid()
			app.showTableList()
			return nil
		case event.Key() == tcell.KeyLeft || event.Rune() == 'h':
			app.moveColumn(-1)
			return nil
		case event.Key() == tcell.KeyRight || event.Rune() == 'l':
			app.moveColumn(1)
			return nil
		case event.Rune() == '/':
			app.dataFilterPrompt()
			return nil
		case event.Rune() == 'F':
			app.showFilterBar()
			return nil
		case event.Rune() == 's' || event.Rune() == 'S':
			app.sortByColumn(event.Rune() == 'S')
			return nil
		case event.Rune() == 'c':
			if app.gridIsTable() {
				app.changeGrid(func(g *gridState) { *g = gridState{} })
			}
			return nil
		case event.Rune() == 'n':
			app.grid.offset += dataPageSize
			_ = app.loadData()
			return nil
		case event.Rune() == 'p':
			app.grid.offset -= dataPageSize
			if app.grid.offset < 0 {
				app.grid.offset = 0
			}
			_ = app.loadData()
			return nil
		case event.Rune() == 'd':
			app.showSchema()
			return nil
		case event.Rune() == 'r':
			_ = app.loadData()
			return nil
		case event.Rune() == 'e':
			app.openSQL(app.lastSQL)
			return nil
		case event.Rune() == 'g':
			app.dataWidget.ScrollToBeginning()
			app.selectCell(1, app.dataCol)
			return nil
		case event.Rune() == 'G':
			app.dataWidget.ScrollToEnd()
			app.selectCell(app.dataWidget.GetRowCount()-1, app.dataCol)
			return nil
		case event.Rune() == 'f':
			app.showRowView()
			return nil
		case event.Rune() == 'E':
			app.showExportPrompt()
			return nil
		case event.Rune() == 'y':
			row, _ := app.dataWidget.GetSelection()
			if row < 1 || row >= app.dataWidget.GetRowCount() {
				return nil
			}
			app.clipCopy(nullToEmpty(app.dataGridCellValue(row, app.dataCol)))
			return nil
		}
		return app.globalKeys(event)
	})
}

// showData loads and displays paginated rows for app.curTable.
func (app *App) showData() {
	app.ensureDataPage()

	// Hide the SQL bar — this is a table browse, not a SQL result.
	app.dataPageFlex.ResizeItem(app.sqlBarView, 0, 0)
	app.sqlBarView.SetText("")

	_ = app.loadData() // shows its error in the grid
	app.selectCell(1, app.dataCol)
	app.switchPage(pageData)
	app.tv.SetFocus(app.dataWidget)
	app.setTooltip(hotkeysData)
}

// loadData runs the query for the current page of app.curTable and fills the
// grid. An error is returned and also shown in the grid.
func (app *App) loadData() error {
	app.dataIsTable = true
	t := app.dataWidget
	t.Clear()

	// Hide the SQL bar — table browse never shows it.
	if app.dataPageFlex != nil {
		app.dataPageFlex.ResizeItem(app.sqlBarView, 0, 0)
		app.sqlBarView.SetText("")
		app.chipsView.SetText(" " + filterChips(app.grid.filters))
		app.dataPageFlex.ResizeItem(app.chipsView, min(len(app.grid.filters), 1), 0)
	}

	parts := strings.SplitN(app.curTable, ".", 2)
	if len(parts) != 2 {
		err := fmt.Errorf("invalid table: %s", app.curTable)
		t.SetCell(0, 0, errCell(err.Error()))
		return err
	}
	schema, table := parts[0], parts[1]

	all := fmt.Sprintf("SELECT * FROM %s.%s", pgIdent(schema), pgIdent(table))
	whereClause := app.grid.where(app.tableColumns)
	if whereClause != "" {
		all += " WHERE " + whereClause
	}
	if order := app.grid.orderBy(); order != "" {
		all += " ORDER BY " + order
	}
	sql := fmt.Sprintf("%s LIMIT %d OFFSET %d", all, dataPageSize, app.grid.offset)
	app.lastSQL = sql

	stmtType := audit.StmtSelect
	if whereClause != "" {
		stmtType = audit.StmtFilter
	}
	start := time.Now()
	result, err := app.client.Query(sql)
	dur := time.Since(start)
	rows := -1
	if err == nil && result != nil {
		rows = len(result.Rows)
	}
	app.logAudit(audit.Record{
		Type:     stmtType,
		Schema:   schema,
		Table:    table,
		SQL:      sql,
		Duration: dur,
		Rows:     rows,
		Err:      err,
	})
	if err != nil {
		t.SetCell(0, 0, errCell(fmt.Sprintf("query error: %v", err)))
		app.setHeader("Data", app.curTable)
		return err
	}

	// exportSQL is only updated on a successful query so that a failed filter
	// does not poison the export with a broken WHERE clause.
	app.exportSQL = all

	// Cache column names and OIDs for filter parsing on subsequent loads.
	app.tableColumns = make([]columnInfo, len(result.Columns))
	for i, name := range result.Columns {
		var oid uint32
		if i < len(result.ColumnOIDs) {
			oid = result.ColumnOIDs[i]
		}
		app.tableColumns[i] = columnInfo{Name: name, OID: oid}
	}

	for col, name := range result.Columns {
		t.SetCell(0, col, app.headerCell(col, name))
	}
	app.markColumn()

	// Render rows with type-aware colours.
	// SetReference stores the raw DB value so the row viewer can read it
	// without being affected by the rendered display text (∅ for NULL, '' for "").
	row := 1
	for _, r := range result.Rows {
		for col, v := range r {
			var oid uint32
			if col < len(result.ColumnOIDs) {
				oid = result.ColumnOIDs[col]
			}
			t.SetCell(row, col, typedCell(v, oid).SetReference(v))
		}
		row++
	}

	if row == 1 {
		t.SetCell(1, 0, errCell(" (no rows)"))
	}

	subtitle := fmt.Sprintf("[#6a6a6a]%s", app.curTable)
	if app.grid.offset > 0 {
		subtitle += fmt.Sprintf("  [#569cd6]offset %d", app.grid.offset)
	}
	if app.grid.filter != "" {
		subtitle += fmt.Sprintf("  [#9cdcfe]filter: %s", tview.Escape(app.grid.filter))
	}
	app.setHeader("Data", subtitle)
	rowCount := row - 1
	app.dataRowCount = rowCount
	app.setInfoStats(fmt.Sprintf("[#c8daf0]%d rows[-]  %s", rowCount, app.statsForCurrentTable()))
	app.showGridFooter()
	t.ScrollToBeginning()
	app.showColumn()
	return nil
}

// headerCell returns the header of a data column. The reference holds the
// plain name; markColumn sets the text. A click makes the column the current one.
func (app *App) headerCell(col int, name string) *tview.TableCell {
	return tview.NewTableCell(" [::b]" + tview.Escape(name) + "[::-]").
		SetReference(name).
		SetTextColor(colColHeaderFg).
		SetBackgroundColor(tcell.ColorDefault).
		SetSelectable(false).
		SetExpansion(1).
		SetClickedFunc(func() bool {
			row, _ := app.dataWidget.GetSelection()
			app.selectCell(row, col)
			return true
		})
}

// showGridFooter shows the conditions and sort order of the table.
func (app *App) showGridFooter() {
	var parts []string
	if where := app.grid.where(app.tableColumns); where != "" {
		parts = append(parts, "WHERE "+where)
	}
	if order := app.grid.sortedBy(); order != "" {
		parts = append(parts, "Sorted by: "+order)
	}
	if len(parts) == 0 {
		app.setFooter("")
		return
	}
	app.setFooter("[#6a6a6a]" + tview.Escape(strings.Join(parts, "  ·  ")) + "[-]")
}

// ── Current column ───────────────────────────────────────────────────────────

// selectCell selects a row and makes col the current column.
func (app *App) selectCell(row, col int) {
	app.dataWidget.Select(row, col)
	app.showColumn()
}

// moveColumn makes the column by steps to the right the current one.
func (app *App) moveColumn(by int) {
	col := app.dataCol + by
	if col < 0 || col >= app.dataWidget.GetColumnCount() {
		return
	}
	row, _ := app.dataWidget.GetSelection()
	app.selectCell(row, col)
}

// markColumn highlights the header of the current column and adds the sort
// marks.
func (app *App) markColumn() {
	for col := range app.dataWidget.GetColumnCount() {
		cell := app.dataWidget.GetCell(0, col)
		name, ok := cell.GetReference().(string)
		if !ok {
			continue // an error message
		}
		attr := "b"
		if col == app.dataCol {
			attr = "br"
		}
		if app.dataIsTable {
			name += app.grid.sortMark(name)
		}
		cell.SetText(" [::" + attr + "]" + tview.Escape(name) + "[::-]")
	}
}

// showColumn scrolls sideways until the current column is visible. tview only
// does this when it selects single cells, which would drop the row highlight.
func (app *App) showColumn() {
	t := app.dataWidget
	_, _, width, _ := t.GetInnerRect()
	rowOffset, first := t.GetOffset()
	first = min(first, app.dataCol)
	used := 0
	for col := app.dataCol; col >= first; col-- {
		colWidth := 0
		for row := range t.GetRowCount() {
			colWidth = max(colWidth, tview.TaggedStringWidth(t.GetCell(row, col).Text))
		}
		if used += colWidth + 1; used > width && col < app.dataCol {
			first = col + 1
			break
		}
	}
	t.SetOffset(rowOffset, first)
}

// ── Filters and sort order ───────────────────────────────────────────────────

// resetGrid forgets everything about the table shown before.
func (app *App) resetGrid() {
	app.grid = gridState{}
	app.dataCol = 0
	app.tableColumns = nil
}

// gridIsTable reports whether the grid can be filtered and sorted, and says so
// in the footer when it cannot.
func (app *App) gridIsTable() bool {
	if !app.dataIsTable {
		app.setFooter("[#dcdcaa]SQL results cannot be filtered or sorted here: change the query, or open the table[-]")
		return false
	}
	if len(app.tableColumns) == 0 {
		_ = app.loadData()
	}
	return len(app.tableColumns) > 0
}

// changeGrid changes the filters or sort order and reloads the first page. If
// the query fails, for example because a value has the wrong type, it goes
// back to the previous state.
func (app *App) changeGrid(change func(g *gridState)) {
	before := app.grid
	change(&app.grid)
	app.grid.offset = 0
	err := app.loadData()
	if err != nil {
		app.grid = before
		_ = app.loadData()
		app.footerError(err)
	}
	app.selectCell(1, app.dataCol)
}

// sortByColumn cycles the sort order of the current column. With add, it keeps
// the other sort levels.
func (app *App) sortByColumn(add bool) {
	if !app.gridIsTable() {
		return
	}
	sorts, ok := cycleSort(app.grid.sorts, app.tableColumns[min(app.dataCol, len(app.tableColumns)-1)].Name, add)
	if !ok {
		app.setFooter(fmt.Sprintf("[#dcdcaa]Already sorted by %d columns — c clears the sort order[-]", maxSortLevels))
		return
	}
	app.changeGrid(func(g *gridState) { g.sorts = sorts })
}

func (app *App) dataFilterPrompt() {
	app.showCmdBar("[::b]filter[::-]", "col=exact  col=%sub%  col>val  freetext…", func(key tcell.Key) {
		if key == tcell.KeyEnter {
			app.grid.filter = app.cmdBar.GetText()
			app.grid.offset = 0
		} else {
			app.grid.filter = ""
		}
		app.hideCmdBar()
		_ = app.loadData()
		app.tv.SetFocus(app.dataWidget)
	})
}

// pgIdent quotes a PostgreSQL identifier safely.
func pgIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
