package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/db"
)

const dataPageSize = 200

// showTableList loads (or refreshes) the table list page and switches to it.
func (app *App) showTableList() {
	if app.tableListWidget == nil {
		app.tableListWidget = tview.NewTable().
			SetBorders(false).
			SetSelectable(true, false).
			SetFixed(1, 0)
		app.tableListWidget.SetBackgroundColor(tcell.ColorDefault)
		app.tableListWidget.SetSelectedStyle(tcell.StyleDefault.Reverse(true))
		app.pages.AddPage(pageTableList, app.tableListWidget, true, false)

		// Show table stats in infoBar automatically as the user scrolls.
		app.tableListWidget.SetSelectionChangedFunc(func(int, int) { app.showTableStats() })
	}

	app.loadTableList(app.curTable)
	app.switchPage(pageTableList)
	app.setHeader("Tables", "")
	app.setTooltip(hotkeysTableList)
	app.setFooter("")

	app.tableListWidget.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyEnter:
			app.tableEnter()
			return nil
		case typed(event) == 'd':
			app.tableSchema()
			return nil
		case typed(event) == '/':
			app.showFuzzy()
			return nil
		case typed(event) == 'r':
			schema, table := app.selectedTable()
			app.loadTableList(schema + "." + table)
			return nil
		case typed(event) == 'e':
			app.openSQL("")
			return nil
		case typed(event) == 'q':
			app.requestQuit()
			return nil
		}
		return app.globalKeys(event)
	})
}

// showTableStats loads the statistics of the selected table in the background
// and shows them in the header.
func (app *App) showTableStats() {
	schema, table := app.selectedTable()
	if table == "" {
		return
	}
	client, wanted := app.client, app.statsWanted.Add(1)
	go func() {
		var info db.Table
		err := client.Exclusive(context.Background(), func(s *db.Session) (err error) {
			if app.statsWanted.Load() != wanted {
				return db.ErrCancelled // the selection has moved on, or a query needs the connection
			}
			info, err = s.TableInfo(schema, table)
			return err
		})
		if err != nil {
			return
		}
		app.tv.QueueUpdateDraw(func() {
			// Drop stats that arrive after leaving the list or switching connection.
			if page, _ := app.pages.GetFrontPage(); page != pageTableList || app.client != client {
				return
			}
			if s, t := app.selectedTable(); s == schema && t == table {
				app.setInfoStats(fmt.Sprintf("[#c8daf0]%s[-]  [#6a6a6a]%s[-]", tview.Escape(schema+"."+table), statsText(info)))
			}
		})
	}()
}

// statsText describes a table in the header.
func statsText(t db.Table) string {
	pk := strings.Join(t.PK, ", ")
	if pk == "" {
		pk = "—"
	}
	return fmt.Sprintf("~%s est  ·  PK: %s  ·  %d indexes", fmtCount(t.EstRows), tview.Escape(pk), t.Indexes)
}

// loadTableList fills the table list and selects the table current.
func (app *App) loadTableList(current string) {
	t := app.tableListWidget
	t.Clear()

	// Header row
	for col, label := range []string{"Schema", "Table", "Type"} {
		cell := tview.NewTableCell(fmt.Sprintf(" [::b]%s[::-]", label)).
			SetTextColor(colColHeaderFg).
			SetBackgroundColor(tcell.ColorDefault).
			SetSelectable(false).
			SetExpansion(1)
		t.SetCell(0, col, cell)
	}

	result, err := app.client.ListTables()
	if err != nil {
		t.SetCell(1, 0, errCell("error: "+tview.Escape(err.Error())))
		return
	}

	filter := strings.ToLower(app.grid.filter)
	row, selected := 1, 1
	for _, r := range result.Rows {
		if len(r) < 2 {
			continue
		}
		schema, table := r[0], r[1]
		tableType := ""
		if len(r) >= 3 {
			tableType = r[2]
		}
		if filter != "" && !strings.Contains(strings.ToLower(schema+"."+table), filter) {
			continue
		}
		if schema+"."+table == current {
			selected = row
		}
		// The reference holds the name, see selectedTable.
		t.SetCell(row, 0, dataCell(" "+tview.Escape(schema)).SetReference(schema))
		t.SetCell(row, 1, dataCell(" "+tview.Escape(table)).SetReference(table))
		t.SetCell(row, 2, dataCell(" "+tableType))
		row++
	}

	if row == 1 {
		t.SetCell(1, 0, errCell(" (no tables found)"))
	}
	t.ScrollToBeginning()
	t.Select(selected, 0) // scrolls as far as needed
}

// tableEnter navigates to data view for the selected table.
func (app *App) tableEnter() {
	schema, table := app.selectedTable()
	if table == "" {
		return
	}
	app.curTable = schema + "." + table
	app.resetGrid()
	app.showData()
}

// tableSchema navigates to the schema browser for the selected table.
func (app *App) tableSchema() {
	schema, table := app.selectedTable()
	if table == "" {
		return
	}
	app.curTable = schema + "." + table
	app.showSchema()
}

// selectedTable returns schema, table for the currently highlighted row.
func (app *App) selectedTable() (string, string) {
	if app.tableListWidget == nil {
		return "", ""
	}
	row, _ := app.tableListWidget.GetSelection()
	if row < 1 || row >= app.tableListWidget.GetRowCount() {
		return "", ""
	}
	schema, _ := app.tableListWidget.GetCell(row, 0).GetReference().(string)
	table, _ := app.tableListWidget.GetCell(row, 1).GetReference().(string)
	return schema, table
}

// ── Cell helpers ─────────────────────────────────────────────────────────────

func dataCell(text string) *tview.TableCell {
	return tview.NewTableCell(text).
		SetTextColor(tcell.ColorWhite).
		SetExpansion(1)
}

func errCell(text string) *tview.TableCell {
	return tview.NewTableCell(text).
		SetTextColor(colError).
		SetExpansion(3).
		SetSelectable(false)
}

// oneLine shows line breaks as a mark. The grid would leave them out.
func oneLine(text string) string { return lineBreaks.Replace(text) }

var lineBreaks = strings.NewReplacer("\r\n", "↵", "\n", "↵", "\r", "↵")

// typedCell returns a table cell coloured and aligned based on the PostgreSQL
// column OID, so numeric values right-align, booleans get semantic colours, etc.
func typedCell(text string, oid uint32) *tview.TableCell {
	if text == db.Null {
		return tview.NewTableCell(" ∅").
			SetTextColor(colNull).
			SetAttributes(tcell.AttrDim).
			SetExpansion(1)
	}
	if text == "" {
		return tview.NewTableCell(" ''").
			SetTextColor(colNull).
			SetAttributes(tcell.AttrDim).
			SetExpansion(1)
	}

	color := tcell.ColorWhite
	align := tview.AlignLeft

	switch oid {
	case oidBool:
		if text == "true" {
			color = colBoolTrue
		} else {
			color = colBoolFalse
		}
	case oidInt2, oidInt4, oidInt8, oidFloat4, oidFloat8, oidNumeric:
		color = colNumber
		align = tview.AlignRight
	case oidUUID:
		color = colUUID
	case oidDate, oidTime, oidTimestamp, oidTimestampTZ, oidInterval:
		color = colTimestamp
	case oidJSON, oidJSONB:
		color = colJSON
	case oidBytea:
		color = colBytes
	}

	return tview.NewTableCell(" " + tview.Escape(oneLine(text))). // [true] is not a colour tag
									SetTextColor(color).
									SetAlign(align).
									SetExpansion(1)
}
