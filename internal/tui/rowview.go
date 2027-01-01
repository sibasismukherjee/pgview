package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/db"
)

const pageRowView = "rowview"

// rowField holds one column's name, current value, and any pending edit.
type rowField struct {
	col      string
	origVal  string // value as loaded from the DB (used in WHERE clause); db.Null if missing
	newVal   string // current edited value (may equal origVal if unchanged)
	oid      uint32
	modified bool
}

// showRowView opens a full-screen overlay displaying all columns of the
// currently selected data-view row as a two-column table (Column | Value).
// Press <e> or <Enter> to edit a field's value, <Ctrl+S> to commit an UPDATE,
// and <Esc> to close.
func (app *App) showRowView() {
	if app.dataWidget == nil {
		return
	}
	if !app.rowSelected() {
		app.setFooter("[#dcdcaa]There is no row to open[-]")
		return
	}
	row, _ := app.dataWidget.GetSelection()
	title := app.curTable
	if !app.dataIsTable {
		title = "SQL result" // it can come from any table
	}
	restoreChrome := app.saveChrome()

	// ── Collect row data ──────────────────────────────────────────────────
	colCount := app.dataWidget.GetColumnCount()
	fields := make([]rowField, 0, colCount)
	for col := 0; col < colCount; col++ {
		var colName string
		if app.dataIsTable && col < len(app.tableColumns) {
			colName = app.tableColumns[col].Name
		} else {
			colName = app.dataGridCellValue(0, col)
		}
		val := app.dataGridCellValue(row, col)
		var oid uint32
		if app.dataIsTable && col < len(app.tableColumns) {
			oid = app.tableColumns[col].OID
		}
		fields = append(fields, rowField{col: colName, origVal: val, newVal: val, oid: oid})
	}

	// ── Row viewer table ──────────────────────────────────────────────────
	t := tview.NewTable().
		SetBorders(true).
		SetSelectable(true, false).
		SetFixed(1, 0)
	t.SetBackgroundColor(tcell.ColorDefault)
	t.SetBordersColor(colBorder)
	t.SetSelectedStyle(tcell.StyleDefault.Reverse(true))

	// Header row
	for col, label := range []string{"Column", "Value"} {
		t.SetCell(0, col, tview.NewTableCell(fmt.Sprintf(" [::b]%s[::-]", label)).
			SetTextColor(colColHeaderFg).
			SetBackgroundColor(tcell.ColorDefault).
			SetSelectable(false).
			SetExpansion(1))
	}

	// ── Helpers ───────────────────────────────────────────────────────────

	editCount := func() int {
		n := 0
		for _, f := range fields {
			if f.modified {
				n++
			}
		}
		return n
	}

	updateFooter := func() {
		n := editCount()
		if n > 0 {
			app.setFooter(fmt.Sprintf("[#dcdcaa]%d unsaved change(s) — Ctrl+S to save, Esc to discard[-]", n))
		} else {
			app.setFooter("")
		}
	}

	populateTable := func() {
		for i, f := range fields {
			var colCell, valCell *tview.TableCell
			if f.modified {
				colCell = tview.NewTableCell(" " + tview.Escape(f.col)).
					SetTextColor(colOK).
					SetExpansion(1)
				var displayVal string
				switch f.newVal {
				case db.Null:
					displayVal = "∅"
				case "":
					displayVal = "''"
				default:
					displayVal = tview.Escape(f.newVal)
				}
				valCell = tview.NewTableCell(" " + displayVal + "  [#6a6a6a](edited)[-]").
					SetTextColor(colOK).
					SetExpansion(2)
			} else {
				colCell = tview.NewTableCell(" " + tview.Escape(f.col)).
					SetTextColor(tcell.ColorWhite).
					SetExpansion(1)
				valCell = typedCell(f.newVal, f.oid)
				valCell.SetExpansion(2)
			}
			t.SetCell(i+1, 0, colCell)
			t.SetCell(i+1, 1, valCell)
		}
	}
	populateTable()

	// ── Frame ─────────────────────────────────────────────────────────────
	frame := tview.NewFrame(t).
		SetBorders(1, 1, 1, 1, 1, 1).
		AddText(fmt.Sprintf(
			"[::b]Row Viewer[::-]  [grey]<e>/<↵>[::-] edit  [grey]<Ctrl+S>[::-] save  [grey]<Esc>[::-] close  [#6a6a6a]· %s · row %d[-]",
			tview.Escape(title), row,
		), true, tview.AlignLeft, colPageTitle)
	frame.SetBackgroundColor(tcell.ColorDefault)
	frame.SetBorderColor(colBorder)

	// ── PK lookup ─────────────────────────────────────────────────────────
	schema, table := splitTable(app.curTable)
	var pk []string // set on the first edit

	// checkEditable reports why the row cannot be edited, or nil.
	checkEditable := func() error {
		if !app.dataIsTable {
			return errors.New("SQL results are read-only: open the table to edit a row")
		}
		if len(pk) > 0 {
			return nil
		}
		if app.tableInfo == nil || len(app.tableInfo.PK) == 0 {
			return fmt.Errorf("%s has no primary key: use the SQL editor to change it", table)
		}
		pk = app.tableInfo.PK
		return nil
	}

	// ── Mount and focus ───────────────────────────────────────────────────
	app.pages.AddPage(pageRowView, frame, true, true)
	app.tv.SetFocus(t)
	app.setHeader("Row Viewer", tview.Escape(title))
	app.setTooltip(hotkeysRowView)
	updateFooter()

	// ── Input capture ─────────────────────────────────────────────────────
	t.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case typed(event) == 'y':
			selRow, _ := t.GetSelection()
			idx := selRow - 1
			if idx >= 0 && idx < len(fields) {
				app.clipCopy(fields[idx].newVal)
			}
			return nil

		case typed(event) == 'e' || event.Key() == tcell.KeyEnter:
			selRow, _ := t.GetSelection()
			idx := selRow - 1
			if idx < 0 || idx >= len(fields) {
				return nil
			}
			if err := checkEditable(); err != nil {
				app.setFooter(fmt.Sprintf("[#f44747]%s[-]", tview.Escape(err.Error())))
				return nil
			}
			f := &fields[idx]
			current := f.newVal
			if current == db.Null {
				current = "NULL"
			}
			app.showCmdBar(
				"[::b]"+tview.Escape(f.col)+"[::-]",
				"new value…",
				func(key tcell.Key) {
					if key == tcell.KeyEnter {
						// The text NULL means a missing value, unless it was there before.
						if text := app.cmdBar.GetText(); text != current {
							f.newVal = text
							if strings.EqualFold(text, "NULL") {
								f.newVal = db.Null
							}
						}
						f.modified = f.newVal != f.origVal
					}
					app.hideCmdBar()
					populateTable()
					app.tv.SetFocus(t)
					app.setTooltip(hotkeysRowView)
					updateFooter()
				},
			)
			// Pre-fill with the current value so the user edits in-place.
			app.cmdBar.SetText(current)
			return nil

		case event.Key() == tcell.KeyCtrlS:
			if editCount() == 0 {
				app.setFooter("[#6a6a6a]No changes to save[-]")
				return nil
			}
			sql, err := buildRowUpdate(schema, table, fields, pk)
			if err != nil {
				app.setFooter(fmt.Sprintf("[#f44747]Not saved: %s[-]", tview.Escape(err.Error())))
				return nil
			}

			var result *db.QueryResult
			var warning string
			app.runInBackground("Saving", func(stop context.Context) {
				err = app.client.Exclusive(stop, func(s *db.Session) (err error) {
					result, warning, err = app.execAudited(s, sql, func(rows int) error {
						if rows != 1 {
							return fmt.Errorf("rolled back, it would change %d rows instead of 1", rows)
						}
						return nil
					})
					return err
				})
			}, func() {
				if err != nil {
					app.setLastDML("UPDATE", sql, "", err)
					app.footerError(fmt.Errorf("Not saved: %w", err)) //nolint:staticcheck // shown to the user
					return
				}
				// Mark saved fields as unmodified.
				for i := range fields {
					if fields[i].modified {
						fields[i].origVal = fields[i].newVal
						fields[i].modified = false
					}
				}
				populateTable()
				app.setLastDML("UPDATE", sql, result.Tag, nil)
				app.loadData(func(error) { // refresh the data view behind
					app.setHeader("Row Viewer", tview.Escape(title))
					app.setFooter(fmt.Sprintf("[#4ec9b0]Saved: %s[-]", result.Tag))
					if warning != "" {
						app.auditWarning(warning)
					}
				})
			})
			return nil

		case event.Key() == tcell.KeyEscape:
			app.pages.RemovePage(pageRowView)
			app.tv.SetFocus(app.dataWidget)
			restoreChrome()
			return nil
		}
		return event
	})
}

// buildRowUpdate returns the UPDATE that saves the modified fields of one row.
// The row is found by the original values of the whole primary key, so that
// edits to the key itself are saved to the correct row.
func buildRowUpdate(schema, table string, fields []rowField, pk []string) (string, error) {
	var sets []string
	for _, f := range fields {
		if !f.modified {
			continue
		}
		val := "NULL"
		if f.newVal != db.Null {
			val = pgQuoteLiteral(f.newVal)
		}
		sets = append(sets, pgIdent(f.col)+" = "+val)
	}
	if len(pk) == 0 {
		return "", errors.New("the table has no primary key")
	}
	conds := make([]string, len(pk))
	for i, col := range pk {
		at := slices.IndexFunc(fields, func(f rowField) bool { return f.col == col })
		if at < 0 {
			return "", fmt.Errorf("primary key column %s is missing", col)
		}
		conds[i] = pgIdent(col) + " = " + pgQuoteLiteral(fields[at].origVal) // never NULL
	}
	return fmt.Sprintf("UPDATE %s.%s SET %s WHERE %s", pgIdent(schema), pgIdent(table),
		strings.Join(sets, ", "), strings.Join(conds, " AND ")), nil
}

// pgQuoteLiteral safely single-quotes a string value for embedding in SQL.
// Single quotes inside the value are doubled per the SQL standard.
func pgQuoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
