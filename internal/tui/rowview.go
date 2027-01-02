package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/db"
)

const pageRowView = "rowview"
const pageTextEdit = "textedit"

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
					displayVal = tview.Escape(oneLine(f.newVal))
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

	// A value with line breaks is shown in full below the table.
	detail := tview.NewTextView()
	detail.SetBackgroundColor(tcell.ColorDefault)
	detail.SetTextColor(colInfoFg)
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(t, 0, 1, true).
		AddItem(detail, 0, 0, false)
	updateDetail := func() {
		row, _ := t.GetSelection()
		if row < 1 || row > len(fields) || !strings.ContainsAny(fields[row-1].newVal, "\r\n") {
			body.ResizeItem(detail, 0, 0)
			return
		}
		text := fields[row-1].newVal
		detail.SetText(text).ScrollToBeginning()
		body.ResizeItem(detail, min(strings.Count(text, "\n")+1, 8), 0)
	}
	t.SetSelectionChangedFunc(func(int, int) { updateDetail() })
	updateDetail()

	// ── Frame ─────────────────────────────────────────────────────────────
	frame := tview.NewFrame(body).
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

	// edited takes the new text of a field. The text NULL means a missing value,
	// unless it was there before.
	edited := func(f *rowField, before, text string) {
		if text != before {
			f.newVal = text
			if strings.EqualFold(text, "NULL") {
				f.newVal = db.Null
			}
		}
		f.modified = f.newVal != f.origVal
	}
	back := func() {
		populateTable()
		updateDetail()
		app.tv.SetFocus(t)
		app.setTooltip(hotkeysRowView)
		updateFooter()
	}

	// ── Input capture ─────────────────────────────────────────────────────
	t.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case typed(event) == '?':
			app.showHelp()
			return nil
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
			if strings.ContainsAny(current, "\r\n") {
				app.editText(f.col, current, func(text string, keep bool) {
					if keep {
						edited(f, current, text)
					}
					back()
				})
				return nil
			}
			app.showCmdBar(
				"[::b]"+tview.Escape(f.col)+"[::-]",
				"new value…",
				func(key tcell.Key) {
					if key == tcell.KeyEnter {
						edited(f, current, app.cmdBar.GetText())
					}
					app.hideCmdBar()
					back()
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

			tag, warning := "", ""
			var current map[string]string // the row in the database, if it does not match
			app.runInBackground("Saving", func(stop context.Context) {
				if app.dmlConfirmThreshold < 0 && !app.ask(question{title: "Save this row", sql: sql, rows: 1}) {
					app.logAbortedDML("UPDATE", sql)
					err = errNotConfirmed
					return
				}
				err = app.client.Exclusive(stop, func(s *db.Session) error {
					changed := 1
					results, warn, err := app.execAudited(s, sql, func(rows int) error {
						if changed = rows; rows != 1 {
							return fmt.Errorf("rolled back, it would change %d rows instead of 1", rows)
						}
						return nil
					})
					if err == nil {
						tag, warning = results[0].Tag, warn
					} else if changed == 0 {
						current, _ = readRow(s, schema, table, fields, pk)
					}
					return err
				})
			}, func() {
				if errors.Is(err, errNotConfirmed) {
					app.tv.SetFocus(t)
					app.setFooter("[#dcdcaa]Not saved, your changes are still here[-]")
					return
				}
				if err != nil {
					app.setLastDML("UPDATE", sql, "", err)
					if text := adoptRow(fields, current); text != "" {
						populateTable()
						updateDetail()
						app.setFooter("[#f44747]" + tview.Escape(text) + "[-]")
						return
					}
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
				app.setLastDML("UPDATE", sql, tag, nil)
				app.loadData(func(error) { // refresh the data view behind
					app.setHeader("Row Viewer", tview.Escape(title))
					app.setFooter(fmt.Sprintf("[#4ec9b0]Saved: %s[-]", tag))
					if warning != "" {
						app.auditWarning(warning)
					}
				})
			})
			return nil

		case event.Key() == tcell.KeyEscape:
			closeView := func() {
				app.pages.RemovePage(pageRowView)
				app.tv.SetFocus(app.dataWidget)
				restoreChrome()
			}
			n := editCount()
			if n == 0 {
				closeView()
				return nil
			}
			app.confirmYes(fmt.Sprintf("discard %d unsaved change(s)?", n), func(yes bool) {
				if yes {
					closeView()
				} else {
					back()
				}
			})
			return nil
		}
		return event
	})
}

// editText opens an editor for a value with several lines. done gets the text,
// and whether to keep it.
func (app *App) editText(name, text string, done func(text string, keep bool)) {
	area := tview.NewTextArea().SetText(text, false)
	area.SetBackgroundColor(tcell.ColorDefault)
	area.SetTextStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite))
	frame := tview.NewFrame(area).
		SetBorders(1, 1, 1, 1, 1, 1).
		AddText("[::b]Edit "+tview.Escape(name)+"[::-]  [grey]<Ctrl+S>[::-] keep the text  [grey]<Esc>[::-] cancel", true, tview.AlignLeft, colPageTitle)
	frame.SetBackgroundColor(tcell.ColorDefault)
	leave := func(keep bool) {
		app.pages.RemovePage(pageTextEdit)
		done(area.GetText(), keep)
	}
	area.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyCtrlS:
			leave(true)
			return nil
		case tcell.KeyEscape:
			if area.GetText() == text {
				leave(false)
				return nil
			}
			app.confirmYes("discard the changes to this text?", func(yes bool) {
				if yes {
					leave(false)
				} else {
					app.tv.SetFocus(area)
				}
			})
			return nil
		}
		return event
	})
	app.pages.AddPage(pageTextEdit, frame, true, true)
	app.tv.SetFocus(area)
	app.setTooltip(hotkeysTextEdit)
	app.setFooter("")
}

// buildRowUpdate returns the UPDATE that saves the modified fields of one row.
// The row is found by the original values of the whole primary key, so that
// edits to the key itself are saved to the correct row. It only matches while
// the modified fields still have their original values.
func buildRowUpdate(schema, table string, fields []rowField, pk []string) (string, error) {
	conds, err := keyConditions(fields, pk)
	if err != nil {
		return "", err
	}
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
		if !slices.Contains(pk, f.col) {
			conds = append(conds, unchanged(f))
		}
	}
	return fmt.Sprintf("UPDATE %s.%s SET %s WHERE %s", pgIdent(schema), pgIdent(table),
		strings.Join(sets, ", "), strings.Join(conds, " AND ")), nil
}

// keyConditions returns the conditions that find the row by its original key.
func keyConditions(fields []rowField, pk []string) ([]string, error) {
	if len(pk) == 0 {
		return nil, errors.New("the table has no primary key")
	}
	conds := make([]string, len(pk))
	for i, col := range pk {
		at := slices.IndexFunc(fields, func(f rowField) bool { return f.col == col })
		if at < 0 {
			return nil, fmt.Errorf("primary key column %s is missing", col)
		}
		conds[i] = pgIdent(col) + " = " + pgQuoteLiteral(fields[at].origVal) // never NULL
	}
	return conds, nil
}

// unchanged returns the condition that a field still has its original value. It
// compares the text, because not every type has an = operator, and a float can
// have more digits than are shown. format uses the same text as the server sends;
// a cast to text does not for some types, such as inet and char(n).
func unchanged(f rowField) string {
	col := pgIdent(f.col)
	switch {
	case f.origVal == db.Null:
		return col + " IS NULL"
	case f.oid == oidBool:
		return col + " = " + f.origVal
	}
	return fmt.Sprintf(`%s IS NOT NULL AND format('%%s', %s) COLLATE "C" = %s`, col, col, pgQuoteLiteral(f.origVal))
}

// readRow returns the current values of the row by column name. The map is empty
// if the row does not exist any more.
func readRow(s *db.Session, schema, table string, fields []rowField, pk []string) (map[string]string, error) {
	conds, err := keyConditions(fields, pk)
	if err != nil {
		return nil, err
	}
	r, err := s.Query(fmt.Sprintf("SELECT * FROM %s.%s WHERE %s", pgIdent(schema), pgIdent(table), strings.Join(conds, " AND ")))
	if err != nil {
		return nil, err
	}
	if len(r.Rows) == 0 {
		return map[string]string{}, nil
	}
	return rowMap(r.Columns, r.Rows[0]), nil
}

// adoptRow takes over what someone else has changed in the row, but keeps the
// edits of the user. It returns what to tell the user, or "" if the row is the
// same. current is nil if it is not known.
func adoptRow(fields []rowField, current map[string]string) string {
	if current == nil {
		return ""
	}
	if len(current) == 0 {
		return "Not saved: the row does not exist any more"
	}
	var changed []string
	for i := range fields {
		f := &fields[i]
		now, ok := current[f.col]
		if !ok || now == f.origVal {
			continue
		}
		if f.modified {
			text := strconv.Quote(sqlPreview(now, 40))
			if now == db.Null {
				text = "NULL"
			}
			changed = append(changed, f.col+" is now "+text)
		} else {
			f.newVal = now
		}
		f.origVal = now
		f.modified = f.newVal != f.origVal
	}
	if len(changed) == 0 {
		return ""
	}
	return "Not saved, someone else has changed the row: " + strings.Join(changed, ", ") + ". Ctrl+S overwrites it"
}

// pgQuoteLiteral safely single-quotes a string value for embedding in SQL.
// Single quotes inside the value are doubled per the SQL standard.
func pgQuoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
