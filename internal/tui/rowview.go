package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const pageRowView = "rowview"

// rowField holds one column's name, current value, and any pending edit.
type rowField struct {
	col      string
	origVal  string // value as loaded from the DB (used in WHERE clause)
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
	row, _ := app.dataWidget.GetSelection()
	if row < 1 {
		return
	}

	// ── Collect row data ──────────────────────────────────────────────────
	colCount := app.dataWidget.GetColumnCount()
	fields := make([]rowField, 0, colCount)
	for col := 0; col < colCount; col++ {
		var colName string
		if app.dataIsTable && col < len(app.tableColumns) {
			colName = app.tableColumns[col].Name
		} else {
			colName = strings.TrimSpace(app.dataWidget.GetCell(0, col).Text)
		}
		// Read the raw DB value from the cell reference (set by typedCell callers).
		// This preserves the distinction between SQL NULL ("NULL") and empty string
		// ("") regardless of how the cell is rendered (∅ vs '').
		var val string
		cell := app.dataWidget.GetCell(row, col)
		if ref := cell.GetReference(); ref != nil {
			val = ref.(string)
		} else {
			val = strings.TrimSpace(cell.Text)
		}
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
				colCell = tview.NewTableCell(" " + f.col).
					SetTextColor(colOK).
					SetExpansion(1)
				var displayVal string
				switch {
				case strings.EqualFold(f.newVal, "NULL"):
					displayVal = "∅"
				case f.newVal == "":
					displayVal = "''"
				default:
					displayVal = tview.Escape(f.newVal)
				}
				valCell = tview.NewTableCell(" " + displayVal + "  [#6a6a6a](edited)[-]").
					SetTextColor(colOK).
					SetExpansion(2)
			} else {
				colCell = tview.NewTableCell(" " + f.col).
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
			app.curTable, row,
		), true, tview.AlignLeft, colPageTitle)
	frame.SetBackgroundColor(tcell.ColorDefault)
	frame.SetBorderColor(colBorder)

	// ── PK lookup ─────────────────────────────────────────────────────────
	schema, table := splitTable(app.curTable)
	var pk []string // looked up on the first edit

	// checkEditable reports why the row cannot be edited, or nil.
	checkEditable := func() error {
		if !app.dataIsTable {
			return errors.New("SQL results are read-only: open the table to edit a row")
		}
		if len(pk) > 0 {
			return nil
		}
		cols, err := app.client.PrimaryKey(schema, table)
		if err != nil {
			return fmt.Errorf("reading the primary key failed: %w", err)
		}
		if len(cols) == 0 {
			return fmt.Errorf("%s has no primary key: use the SQL editor to change it", table)
		}
		pk = cols
		return nil
	}

	// ── Mount and focus ───────────────────────────────────────────────────
	app.pages.AddPage(pageRowView, frame, true, true)
	app.tv.SetFocus(t)
	app.setHeader("Row Viewer", app.curTable)
	app.setTooltip(hotkeysRowView)
	updateFooter()

	// ── Input capture ─────────────────────────────────────────────────────
	t.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Rune() == 'y':
			selRow, _ := t.GetSelection()
			idx := selRow - 1
			if idx >= 0 && idx < len(fields) {
				app.clipCopy(nullToEmpty(fields[idx].newVal))
			}
			return nil

		case event.Rune() == 'e' || event.Key() == tcell.KeyEnter:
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
			app.showCmdBar(
				fmt.Sprintf("[::b]%s[::-]", f.col),
				"new value…",
				func(key tcell.Key) {
					if key == tcell.KeyEnter {
						f.newVal = app.cmdBar.GetText()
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
			app.cmdBar.SetText(f.newVal)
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

			app.setFooter("[#4ec9b0]Saving…[-]")
			app.tv.ForceDraw()

			result, notUndoable, err := app.execAudited(sql, "UPDATE", 1)
			if err != nil {
				app.setFooter(fmt.Sprintf("[#f44747]Not saved: %s[-]", tview.Escape(err.Error())))
				app.setLastDML("UPDATE", sql, "", err)
				return nil
			}

			// Mark saved fields as unmodified.
			for i := range fields {
				if fields[i].modified {
					fields[i].origVal = fields[i].newVal
					fields[i].modified = false
				}
			}
			populateTable()

			tag := "UPDATE 1"
			if result != nil && result.Tag != "" {
				tag = result.Tag
			}
			app.setLastDML("UPDATE", sql, tag, nil)
			app.setFooter(fmt.Sprintf("[#4ec9b0]Saved: %s[-]", tag))
			app.loadData() // refresh the data view in background
			if notUndoable != "" {
				app.setFooter(notUndoableText(notUndoable))
			}
			return nil

		case event.Key() == tcell.KeyEscape:
			app.pages.RemovePage(pageRowView)
			app.tv.SetFocus(app.dataWidget)
			app.setHeader("Data", app.curTable)
			app.setTooltip(hotkeysData)
			app.setFooter("")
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
		if !strings.EqualFold(f.newVal, "NULL") {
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
