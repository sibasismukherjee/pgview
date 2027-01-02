package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const pageHelp = "help"

// helpSection lists the keys of one view.
type helpSection struct {
	page, title string
	keys        [][2]string // key, meaning
}

var helpSections = []helpSection{
	{pageTableList, "Tables", [][2]string{
		{"↵", "show the rows of the table"},
		{"d", "schema browser"},
		{"/", "search all schemas"},
		{"r", "refresh"},
		{"e", "SQL editor"},
		{"q", "quit"},
	}},
	{pageData, "Data and SQL results", [][2]string{
		{"↑ ↓", "choose the row"},
		{"← → / h l", "choose the column"},
		{"n / p", "next / previous page"},
		{"g / G", "first / last row of the page"},
		{"/", "filter: col=val, col!=val, col=%part%, col>val, or any text"},
		{"F", "add a filter for the current column"},
		{"x", "remove the filter that was added last"},
		{"s / S", "sort by the current column / add it as a further level"},
		{"c", "clear all filters and the sort order"},
		{"f", "show and edit the row"},
		{"y", "copy the value"},
		{"E", "export to CSV or JSON"},
		{"[ / ]", "previous / next result, when several statements ran"},
		{"r", "refresh, or run the SQL again"},
		{"d", "schema browser"},
		{"e", "SQL editor"},
		{"Esc", "back to the tables"},
	}},
	{pageRowView, "Row viewer", [][2]string{
		{"↑ ↓", "choose the field"},
		{"e / ↵", "edit the field; NULL means no value"},
		{"Ctrl+S", "save the changes"},
		{"y", "copy the field"},
		{"Esc", "close; asks if there are unsaved changes"},
	}},
	{pageSchema, "Schema browser", [][2]string{
		{"1 2 3 4", "Columns, Indexes, Constraints, DDL"},
		{"Tab / Shift+Tab", "next / previous tab"},
		{"↵", "show the rows of the table"},
		{"e", "SQL editor"},
		{"Esc", "back to the tables"},
		{"q", "quit"},
	}},
	{pageSQLEditor, "SQL editor", [][2]string{
		{"Ctrl+E", "run"},
		{"Ctrl+X", "show the query plan"},
		{"Tab", "accept the completion"},
		{"Ctrl+R", "history"},
		{"Ctrl+T", "templates"},
		{"Ctrl+S / Ctrl+P", "save a bookmark / open the bookmarks"},
		{"Ctrl+L", "clear the text"},
		{"Ctrl+Z / Ctrl+Y", "undo / redo, also after loading a template or bookmark"},
		{"Esc", "close; the text is kept until you run it"},
	}},
	{pagePlan, "Query plan", [][2]string{
		{"a", "run the query and measure it (EXPLAIN ANALYZE)"},
		{"↑ ↓", "scroll"},
		{"Esc", "back to the editor"},
	}},
	{pageConnections, "Connections", [][2]string{
		{"↵", "connect"},
		{"a / e / d", "add / edit / delete a connection"},
		{"Esc", "back, or quit at startup"},
	}},
	{"", "Everywhere", [][2]string{
		{"?", "this help, except where you type text"},
		{"Esc", "cancel a running query"},
		{"Ctrl+A", "audit mode on or off (tables, data, and schema)"},
		{"Ctrl+N or :connect", "switch the connection (tables, data, and schema)"},
		{"Ctrl+C", "cancel a running query, otherwise quit"},
	}},
}

// helpText returns the keys of all views, those that work on page first.
func helpText(page string) string {
	var first, everywhere, rest strings.Builder
	for _, s := range helpSections {
		b := &rest
		switch s.page {
		case page:
			b = &first
		case "":
			b = &everywhere
		}
		fmt.Fprintf(b, "\n [#569cd6::b]%s[-::-]\n", s.title)
		for _, k := range s.keys {
			pad := strings.Repeat(" ", max(20-tview.TaggedStringWidth(tview.Escape(k[0])), 1))
			fmt.Fprintf(b, "   [#569cd6]%s[-]%s%s\n", tview.Escape(k[0]), pad, tview.Escape(k[1]))
		}
	}
	return first.String() + everywhere.String() + rest.String()
}

// showHelp lists the keys over the current view.
func (app *App) showHelp() {
	page, _ := app.pages.GetFrontPage()
	focus := app.tv.GetFocus()
	restoreChrome := app.saveChrome()

	view := tview.NewTextView().SetDynamicColors(true).SetText(helpText(page))
	view.SetBackgroundColor(tcell.ColorDefault)
	view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape || typed(event) == '?' || typed(event) == 'q' {
			app.pages.RemovePage(pageHelp)
			restoreChrome()
			app.tv.SetFocus(focus)
			return nil
		}
		return event
	})
	app.pages.AddPage(pageHelp, view, true, true)
	app.tv.SetFocus(view)
	app.setHeader("Help", "")
	app.setTooltip(hotkeysHelp)
	app.setFooter("")
}
