package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/db"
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
		case event.Key() == tcell.KeyLeft || typed(event) == 'h':
			app.moveColumn(-1)
			return nil
		case event.Key() == tcell.KeyRight || typed(event) == 'l':
			app.moveColumn(1)
			return nil
		case typed(event) == '/':
			if app.gridIsTable() {
				app.dataFilterPrompt()
			}
			return nil
		case typed(event) == 'F':
			app.showFilterBar()
			return nil
		case typed(event) == 's' || typed(event) == 'S':
			app.sortByColumn(typed(event) == 'S')
			return nil
		case typed(event) == 'c':
			if app.gridIsTable() {
				app.changeGrid(func(g *gridState) { *g = gridState{} })
			}
			return nil
		case typed(event) == 'x':
			app.removeLastFilter()
			return nil
		case typed(event) == '[':
			app.switchResult(-1)
			return nil
		case typed(event) == ']':
			app.switchResult(1)
			return nil
		case typed(event) == 'n':
			app.movePage(dataPageSize)
			return nil
		case typed(event) == 'p':
			app.movePage(-dataPageSize)
			return nil
		case typed(event) == 'd':
			app.showSchema()
			return nil
		case typed(event) == 'r':
			if app.dataIsTable {
				app.tableInfo = nil // read the estimated rows again as well
				app.loadData(nil)
			} else {
				app.executeWithGuards(app.lastSQL, true)
			}
			return nil
		case typed(event) == 'e':
			app.openSQL(app.lastSQL)
			return nil
		case typed(event) == 'g':
			app.dataWidget.ScrollToBeginning()
			app.selectCell(1, app.dataCol)
			return nil
		case typed(event) == 'G':
			app.dataWidget.ScrollToEnd()
			app.selectCell(app.dataWidget.GetRowCount()-1, app.dataCol)
			return nil
		case typed(event) == 'f':
			app.showRowView()
			return nil
		case typed(event) == 'E':
			app.showExportPrompt()
			return nil
		case typed(event) == 'y':
			row, _ := app.dataWidget.GetSelection()
			if row < 1 || row >= app.dataWidget.GetRowCount() {
				return nil
			}
			if app.rowSelected() {
				app.clipCopy(app.dataGridCellValue(row, app.dataCol))
			}
			return nil
		}
		return app.globalKeys(event)
	})
}

// showData loads and displays paginated rows for app.curTable.
func (app *App) showData() {
	app.ensureDataPage()
	app.loadData(func(error) { // an error is shown in the grid
		app.selectCell(1, app.dataCol)
		app.switchPage(pageData)
		app.tv.SetFocus(app.dataWidget)
		app.setTooltip(hotkeysData)
	})
}

// loadData runs the query for the current page of app.curTable and fills the
// grid. done runs afterwards and may be nil. If the query fails while the grid
// shows the table, the rows stay and the error is shown in the footer.
func (app *App) loadData(done func(err error)) {
	if done == nil {
		done = func(error) {}
	}
	schema, table, ok := strings.Cut(app.curTable, ".")
	if !ok {
		err := fmt.Errorf("invalid table: %s", app.curTable)
		app.loadFailed(err)
		done(err)
		return
	}
	grid, info := app.grid, app.tableInfo
	where, err := grid.where(app.tableColumns)
	if err != nil {
		app.loadFailed(err)
		done(err)
		return
	}

	var all, sql string
	var result *db.QueryResult
	hasNext := false
	app.runInBackground("Loading "+app.curTable, func(stop context.Context) {
		err = app.client.Exclusive(stop, func(s *db.Session) error {
			if info == nil {
				loaded, err := s.TableInfo(schema, table)
				if err != nil {
					return err
				}
				info = &loaded
			}
			all = fmt.Sprintf("SELECT * FROM %s.%s", pgIdent(schema), pgIdent(table))
			stmtType := audit.StmtSelect
			if where != "" {
				all += " WHERE " + where
				stmtType = audit.StmtFilter
			}
			if order := grid.orderBy(*info); order != "" {
				all += " ORDER BY " + order
			}
			sql = fmt.Sprintf("%s LIMIT %d OFFSET %d", all, dataPageSize, grid.offset)
			// One row more shows whether there is another page.
			query := fmt.Sprintf("%s LIMIT %d OFFSET %d", all, dataPageSize+1, grid.offset)

			start := time.Now()
			var err error
			result, err = s.Query(query)
			rec := audit.Record{Type: stmtType, Schema: schema, Table: table, SQL: query, Duration: time.Since(start), Rows: -1, Err: err}
			if err == nil {
				rec.Rows = len(result.Rows)
				if hasNext = len(result.Rows) > dataPageSize; hasNext {
					result.Rows = result.Rows[:dataPageSize]
				}
			}
			app.logAudit(rec)
			return err
		})
	}, func() {
		if err != nil {
			app.loadFailed(err)
		} else {
			app.tableInfo = info
			app.lastSQL, app.exportSQL = sql, all
			app.dataHasNext = hasNext
			app.showRows(result)
		}
		done(err)
	})
}

// loadFailed shows why the rows could not be loaded.
func (app *App) loadFailed(err error) {
	if app.dataIsTable && len(app.tableColumns) > 0 {
		app.footerError(err) // the rows, filters, and query stay as they were
		return
	}
	app.dataIsTable = true
	app.sqlResult, app.sqlResults = nil, nil
	app.exportSQL = ""
	app.dataWidget.Clear()
	app.hideBars()
	app.dataWidget.SetCell(0, 0, errCell(tview.Escape(err.Error())))
	app.setHeader("Data", tview.Escape(app.curTable))
	app.setFooter("")
}

// hideBars hides the lines above the grid.
func (app *App) hideBars() {
	app.sqlBarView.SetText("")
	app.dataPageFlex.ResizeItem(app.sqlBarView, 0, 0)
	app.dataPageFlex.ResizeItem(app.chipsView, 0, 0)
}

// showRows fills the grid with a page of app.curTable.
func (app *App) showRows(result *db.QueryResult) {
	app.dataIsTable = true
	app.sqlResult, app.sqlResults = nil, nil
	app.hideBars()
	app.chipsView.SetText(" " + filterChips(app.grid.filters))
	app.dataPageFlex.ResizeItem(app.chipsView, min(len(app.grid.filters), 1), 0)

	// Cache column names and OIDs for filter parsing on subsequent loads.
	app.tableColumns = make([]columnInfo, len(result.Columns))
	for i, name := range result.Columns {
		app.tableColumns[i] = columnInfo{Name: name, OID: result.ColumnOIDs[i]}
	}
	app.fillGrid(result)
	if len(result.Rows) == 0 {
		app.dataWidget.SetCell(1, 0, errCell(" (no rows)"))
	}

	subtitle := "[#6a6a6a]" + tview.Escape(app.curTable)
	if app.grid.offset > 0 {
		subtitle += fmt.Sprintf("  [#569cd6]offset %d", app.grid.offset)
	}
	if app.grid.filter != "" {
		subtitle += "  [#9cdcfe]filter: " + tview.Escape(app.grid.filter)
	}
	app.setHeader("Data", subtitle)
	app.dataRowCount = len(result.Rows)
	app.setInfoStats(fmt.Sprintf("[#c8daf0]%d rows[-]  [#6a6a6a]%s[-]", app.dataRowCount, statsText(*app.tableInfo)))
	app.showGridFooter()
	app.dataWidget.ScrollToBeginning()
	app.showColumn()
}

// fillGrid shows the header and the rows of a result.
func (app *App) fillGrid(result *db.QueryResult) {
	t := app.dataWidget
	t.Clear()
	for col, name := range result.Columns {
		t.SetCell(0, col, app.headerCell(col, name))
	}
	app.markColumn()
	// The reference holds the value from the database, so that other views do
	// not depend on the text in the cell (∅ for NULL, '' for an empty string).
	for row, r := range result.Rows {
		for col, v := range r {
			t.SetCell(row+1, col, typedCell(v, result.ColumnOIDs[col]).SetReference(v))
		}
	}
}

// rowSelected reports whether the selection is on a row with values. It is not
// in an empty result, or after an error.
func (app *App) rowSelected() bool {
	row, _ := app.dataWidget.GetSelection()
	return row >= 1 && row < app.dataWidget.GetRowCount() && app.dataWidget.GetCell(row, 0).GetReference() != nil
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
	if where, err := app.grid.where(app.tableColumns); err == nil && where != "" {
		parts = append(parts, "WHERE "+where)
	}
	if order := app.grid.sortedBy(); order != "" {
		parts = append(parts, "Sorted by: "+order)
	}
	text := ""
	if len(parts) > 0 {
		text = "[#6a6a6a]" + tview.Escape(strings.Join(parts, "  ·  ")) + "[-]"
	}
	// PostgreSQL may return the rows in another order for the next page.
	if info := app.tableInfo; info != nil && !app.grid.stableOrder(*info) && (app.grid.offset > 0 || app.dataHasNext) {
		if text != "" {
			text += "  "
		}
		text += "[#dcdcaa]No primary key: rows can repeat or be missing while paging[-]"
	}
	app.setFooter(text)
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
	app.tableInfo = nil
}

// gridIsTable reports whether the grid can be filtered and sorted, and says so
// in the footer when it cannot.
func (app *App) gridIsTable() bool {
	if !app.dataIsTable {
		app.setFooter("[#dcdcaa]SQL results cannot be filtered or sorted here: change the query, or open the table[-]")
		return false
	}
	if len(app.tableColumns) == 0 {
		app.setFooter("[#dcdcaa]The table is not loaded: press r to try again[-]")
		return false
	}
	return true
}

// changeGrid changes the filters or sort order and reloads the first page. If
// the query fails, for example because a value has the wrong type, it goes
// back to the previous state.
func (app *App) changeGrid(change func(g *gridState)) {
	before := app.grid
	change(&app.grid)
	app.grid.offset = 0
	app.loadData(func(err error) {
		if err != nil {
			app.grid = before
			return
		}
		app.selectCell(1, app.dataCol)
	})
}

// movePage goes by rows forward or back.
func (app *App) movePage(by int) {
	if !app.dataIsTable {
		app.setFooter("[#dcdcaa]SQL results have no pages: all rows are shown[-]")
		return
	}
	switch {
	case by > 0 && !app.dataHasNext:
		app.setFooter("[#dcdcaa]This is the last page[-]")
		return
	case by < 0 && app.grid.offset == 0:
		app.setFooter("[#dcdcaa]This is the first page[-]")
		return
	}
	before := app.grid.offset
	app.grid.offset = max(before+by, 0)
	app.loadData(func(err error) {
		if err != nil {
			app.grid.offset = before
		}
	})
}

// removeLastFilter removes the filter that was added last with F.
func (app *App) removeLastFilter() {
	if !app.gridIsTable() {
		return
	}
	n := len(app.grid.filters)
	if n == 0 {
		app.setFooter("[#dcdcaa]There is no filter that was added with F — c clears the / filter and the sort order[-]")
		return
	}
	app.changeGrid(func(g *gridState) { g.filters = slices.Clone(g.filters[:n-1]) })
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
		filter := "" // Esc clears it
		if key == tcell.KeyEnter {
			filter = app.cmdBar.GetText()
		}
		app.hideCmdBar()
		app.tv.SetFocus(app.dataWidget)
		app.changeGrid(func(g *gridState) { g.filter = filter })
	})
}

// pgIdent quotes a PostgreSQL identifier safely.
func pgIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
