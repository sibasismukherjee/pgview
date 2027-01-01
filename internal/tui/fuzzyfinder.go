package tui

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/audit"
)

const pageFuzzy = "fuzzy"

// fuzzyItem holds one schema.table pair together with the match result for
// the current query (score and matched character positions).
type fuzzyItem struct {
	schema    string
	table     string
	score     int
	positions []int // characters of "schema.table" that matched, counted from 0
}

// showFuzzy opens the fuzzy table-search overlay over the table list.
// Pressing '/' in the table list calls this. The overlay is recreated fresh
// each time so the input is always empty and results show all tables.
func (app *App) showFuzzy() {
	app.pages.RemovePage(pageFuzzy)

	// ── Input field ───────────────────────────────────────────────────────
	fuzzyInput := tview.NewInputField().
		SetLabel(" / ").
		SetLabelColor(colPageTitle).
		SetFieldBackgroundColor(tcell.ColorDefault).
		SetFieldTextColor(tcell.ColorDefault)
	fuzzyInput.SetBackgroundColor(tcell.ColorDefault)

	// ── Results table ────────────────────────────────────────────────────
	fuzzyTable := tview.NewTable().SetSelectable(true, false)
	fuzzyTable.SetBackgroundColor(tcell.ColorDefault)
	fuzzyTable.SetSelectedStyle(tcell.StyleDefault.Reverse(true))

	// Pre-load all schema+table pairs once.
	var allItems []fuzzyItem
	if app.client != nil {
		fuzzyStart := time.Now()
		result, err := app.client.ListTables()
		app.logAudit(audit.Record{
			Type:     audit.StmtFuzzy,
			SQL:      "-- list all tables (fuzzy finder)",
			Duration: time.Since(fuzzyStart),
			Rows:     -1,
			Err:      err,
		})
		if err == nil {
			for _, row := range result.Rows {
				if len(row) >= 2 {
					allItems = append(allItems, fuzzyItem{schema: row[0], table: row[1]})
				}
			}
		}
	}

	// visibleItems mirrors what's currently displayed in fuzzyTable row-for-row.
	var visibleItems []fuzzyItem

	populate := func(query string) {
		fuzzyTable.Clear()
		visibleItems = visibleItems[:0]

		if query == "" {
			visibleItems = append(visibleItems, allItems...)
		} else {
			for _, item := range allItems {
				score, positions := tableScore(query, item.schema, item.table)
				if score >= 0 {
					item.score = score
					item.positions = positions
					visibleItems = append(visibleItems, item)
				}
			}
			// Sort: highest score first; ties broken alphabetically.
			for i := 1; i < len(visibleItems); i++ {
				for j := i; j > 0 && (visibleItems[j].score > visibleItems[j-1].score ||
					(visibleItems[j].score == visibleItems[j-1].score &&
						visibleItems[j].schema+"."+visibleItems[j].table <
							visibleItems[j-1].schema+"."+visibleItems[j-1].table)); j-- {
					visibleItems[j], visibleItems[j-1] = visibleItems[j-1], visibleItems[j]
				}
			}
		}

		if len(visibleItems) == 0 {
			fuzzyTable.SetCell(0, 0,
				tview.NewTableCell("  [#6a6a6a](no matches)[-]").SetSelectable(false))
			return
		}
		for i, m := range visibleItems {
			fuzzyTable.SetCell(i, 0,
				tview.NewTableCell("  "+fuzzyRender(m)).SetExpansion(1))
		}
	}

	populate("")

	navigate := func() {
		row, _ := fuzzyTable.GetSelection()
		if row < 0 || row >= len(visibleItems) {
			return
		}
		selected := visibleItems[row]
		app.pages.RemovePage(pageFuzzy)
		app.curTable = selected.schema + "." + selected.table
		app.resetGrid()
		app.showData()
	}

	closeFuzzy := func() {
		app.pages.RemovePage(pageFuzzy)
		app.showTableList()
	}

	fuzzyInput.SetChangedFunc(func(text string) {
		populate(text)
		if fuzzyTable.GetRowCount() > 0 {
			fuzzyTable.Select(0, 0)
		}
	})

	// Input field: typing filters; arrows move selection; Enter opens table.
	fuzzyInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEscape:
			closeFuzzy()
			return nil
		case tcell.KeyEnter:
			navigate()
			return nil
		case tcell.KeyDown:
			row, _ := fuzzyTable.GetSelection()
			if row < fuzzyTable.GetRowCount()-1 {
				fuzzyTable.Select(row+1, 0)
			}
			return nil
		case tcell.KeyUp:
			row, _ := fuzzyTable.GetSelection()
			if row > 0 {
				fuzzyTable.Select(row-1, 0)
			}
			return nil
		}
		return event
	})

	// Results table: arrows + Enter from within the table.
	fuzzyTable.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEscape:
			closeFuzzy()
			return nil
		case tcell.KeyEnter:
			navigate()
			return nil
		}
		return event
	})

	fuzzyFlex := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(fuzzyInput, 1, 0, true).
		AddItem(fuzzyTable, 0, 1, false)

	app.pages.AddPage(pageFuzzy, fuzzyFlex, true, true)
	app.tv.SetFocus(fuzzyInput)
	app.setHeader("Search", "all schemas  —  type to filter")
	app.setTooltip(hotkeysFuzzy)
	app.setFooter("")
}

// ── Fuzzy scoring ─────────────────────────────────────────────────────────────

// fuzzyScore finds the characters of query in target, in this order and without
// regard to case. It returns a score and the matched characters, counted from
// 0, or (-1, nil) when target does not contain them. A higher score is a better
// match: the whole query in one piece beats letters spread over the target, and
// so do runs of letters and matches at the start of a word.
func fuzzyScore(query, target string) (score int, positions []int) {
	q, t := foldRunes(query), foldRunes(target)
	rate := func(positions []int) int {
		score := len(positions) * 10
		for i, p := range positions {
			if i > 0 && p == positions[i-1]+1 {
				score += 5 // consecutive run bonus
			}
			if p == 0 || t[p-1] == '.' || t[p-1] == '_' || t[p-1] == ' ' {
				score += 3 // word-boundary bonus
			}
		}
		return score
	}
	score = -1
	for start := 0; len(q) > 0 && start+len(q) <= len(t); start++ {
		if !slices.Equal(t[start:start+len(q)], q) {
			continue
		}
		piece := make([]int, len(q))
		for i := range piece {
			piece[i] = start + i
		}
		// On a tie, the later one: the table name comes after the schema.
		if s := rate(piece) + 100; s >= score {
			score, positions = s, piece
		}
	}
	if score >= 0 {
		return score, positions
	}
	for i := 0; i < len(t) && len(positions) < len(q); i++ {
		if t[i] == q[len(positions)] {
			positions = append(positions, i)
		}
	}
	if len(positions) < len(q) {
		return -1, nil
	}
	return rate(positions), positions
}

// foldRunes returns the lower-case characters of s, one for each of its
// characters.
func foldRunes(s string) []rune {
	runes := []rune(s)
	for i, r := range runes {
		runes[i] = unicode.ToLower(r)
	}
	return runes
}

// tableScore is fuzzyScore for "schema.table". A table whose name is the query,
// or starts with it, comes first.
func tableScore(query, schema, table string) (score int, positions []int) {
	score, positions = fuzzyScore(query, schema+"."+table)
	if score < 0 {
		return score, positions
	}
	name, q := string(foldRunes(table)), string(foldRunes(query))
	switch {
	case name == q || string(foldRunes(schema))+"."+name == q:
		score += 100
	case strings.HasPrefix(name, q):
		score += 50
	}
	return score, positions
}

// fuzzyRender builds a tview-tagged display string for one fuzzy match.
// Schema part: muted gray; table part: white; matched characters: blue.
func fuzzyRender(item fuzzyItem) string {
	full := []rune(item.schema + "." + item.table)
	nameAt := len([]rune(item.schema)) + 1
	color := func(i int) string {
		switch {
		case slices.Contains(item.positions, i):
			return "#569cd6"
		case i < nameAt:
			return "#6a6a6a"
		}
		return ""
	}
	// Characters of one colour stay together, so that Escape sees all of a
	// name such as "[red]".
	var b strings.Builder
	for start := 0; start < len(full); {
		end := start + 1
		for end < len(full) && color(end) == color(start) && end != nameAt && end != nameAt-1 {
			end++
		}
		text := tview.Escape(string(full[start:end]))
		if c := color(start); c != "" {
			text = "[" + c + "]" + text + "[-]"
		}
		b.WriteString(text)
		start = end
	}
	return b.String()
}
