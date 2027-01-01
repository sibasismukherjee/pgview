package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/rivo/tview"

	cliputil "github.com/sibasismukherjee/pgview/internal/clipboard"
	"github.com/sibasismukherjee/pgview/internal/db"
)

const clipPreviewMax = 40

// clipCopy writes a value to the clipboard and shows a brief confirmation in
// the footer. Errors (no clipboard tool available) are shown in red. A missing
// or empty value is not copied, because not every clipboard tool accepts one.
func (app *App) clipCopy(text string) {
	switch text {
	case db.Null:
		app.setFooter("[#dcdcaa]Nothing to copy: the value is NULL[-]")
		return
	case "":
		app.setFooter("[#dcdcaa]Nothing to copy: the value is empty[-]")
		return
	}
	if err := cliputil.Write(text); err != nil {
		app.setFooter("[#f44747]clipboard: " + tview.Escape(err.Error()) + "[-]")
		return
	}
	preview := text
	if utf8.RuneCountInString(preview) > clipPreviewMax {
		runes := []rune(preview)
		preview = string(runes[:clipPreviewMax]) + "…"
	}
	app.setFooter("[#4ec9b0]Copied:[-] " + tview.Escape(strings.Join(strings.Fields(preview), " ")))
}

// dataGridCellValue returns the raw DB value for the cell at (row, col) in
// the data widget. It reads from the cell reference (set by typedCell callers)
// so the returned value is the original string from the DB, not the rendered
// glyph (db.Null, not "∅").
func (app *App) dataGridCellValue(row, col int) string {
	cell := app.dataWidget.GetCell(row, col)
	if ref := cell.GetReference(); ref != nil {
		return ref.(string)
	}
	return strings.TrimSpace(cell.Text)
}
