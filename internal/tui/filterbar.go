package tui

import (
	"fmt"
	"slices"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Parts of the filter bar, in Tab order.
const (
	partValue = iota
	partColumn
	partOp
	partCount
)

// filterBar builds one column filter in the command bar.
type filterBar struct {
	app   *App
	cols  []columnInfo
	col   int // index into cols
	op    int // index into filterOps
	part  int // the part that the arrow keys change
	value string
}

// showFilterBar opens the filter bar for the current column.
func (app *App) showFilterBar() {
	if !app.gridIsTable() {
		return
	}
	b := &filterBar{app: app, cols: slices.Clone(app.tableColumns), col: min(app.dataCol, len(app.tableColumns)-1)}
	app.showCmdBar("", "value", nil)
	app.cmdBar.SetInputCapture(b.keys)
	app.setTooltip(hotkeysFilterBar)
	app.setFooter("")
	b.refresh()
}

func (b *filterBar) takesValue() bool { return opTakesValue(filterOps[b.op]) }

// refresh redraws the label, with the active part highlighted.
func (b *filterBar) refresh() {
	mark := func(part int, text string) string {
		if b.part == part {
			return "[::br]" + tview.Escape(text) + "[::-]"
		}
		return "[::b]" + tview.Escape(text) + "[::-]"
	}
	b.app.cmdBar.SetLabel(fmt.Sprintf(" filter  %s  %s  ", mark(partColumn, b.cols[b.col].Name), mark(partOp, filterOps[b.op])))
	if b.takesValue() {
		b.app.cmdBar.SetPlaceholder("value").SetText(b.value)
	} else {
		b.app.cmdBar.SetPlaceholder("(no value)").SetText("")
	}
}

func (b *filterBar) keys(event *tcell.EventKey) *tcell.EventKey {
	if b.takesValue() {
		b.value = b.app.cmdBar.GetText()
	}
	step := 0
	switch event.Key() {
	case tcell.KeyEscape:
		b.close()
		return nil
	case tcell.KeyEnter:
		b.apply()
		return nil
	case tcell.KeyTab, tcell.KeyBacktab:
		move := 1
		if event.Key() == tcell.KeyBacktab {
			move = partCount - 1
		}
		b.part = (b.part + move) % partCount
		if b.part == partValue && !b.takesValue() {
			b.part = (b.part + move) % partCount
		}
	case tcell.KeyUp:
		step = -1
	case tcell.KeyDown:
		step = 1
	case tcell.KeyLeft, tcell.KeyRight:
		if b.part == partValue {
			return event // moves the text cursor
		}
		step = 1
		if event.Key() == tcell.KeyLeft {
			step = -1
		}
	default:
		if b.part == partValue {
			return event
		}
		return nil
	}
	if b.part == partColumn {
		b.col = (b.col + step + len(b.cols)) % len(b.cols)
	} else {
		b.op = (b.op + step + len(filterOps)) % len(filterOps)
		if !b.takesValue() && b.part == partValue {
			b.part = partOp
		}
	}
	b.refresh()
	return nil
}

func (b *filterBar) close() {
	b.app.hideCmdBar()
	b.app.tv.SetFocus(b.app.dataWidget)
	b.app.setTooltip(hotkeysData)
	b.app.showGridFooter()
}

func (b *filterBar) apply() {
	c, op := b.cols[b.col], filterOps[b.op]
	f := columnFilter{col: c.Name, op: op, oid: c.OID}
	if b.takesValue() {
		f.val = b.value
		if f.val == "" && op != "=" && op != "!=" { // = '' finds empty strings
			b.app.setFooter("[#f44747]Enter a value to compare with[-]")
			return
		}
	}
	b.close()
	if slices.Contains(b.app.grid.filters, f) {
		return
	}
	b.app.changeGrid(func(g *gridState) { g.filters = append(slices.Clone(g.filters), f) })
}
