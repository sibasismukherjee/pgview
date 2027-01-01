package tui

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/config"
)

const pageBookmarks = "bookmarks"

// saveBookmark asks for a name and saves sql under it. done runs afterwards
// and returns the focus to the editor.
func (app *App) saveBookmark(sql string, done func()) {
	if strings.TrimSpace(sql) == "" {
		app.setFooter("[#f44747]Nothing to save: the editor is empty[-]")
		return
	}
	path, err := config.BookmarksPath()
	if err != nil {
		app.footerError(err)
		return
	}

	save := func(name string, replace bool) error {
		err := config.AddBookmark(path, config.Bookmark{Name: name, SQL: sql}, replace)
		if err == nil {
			app.setFooter(fmt.Sprintf("[#4ec9b0]Saved bookmark %s[-]", tview.Escape(strconv.Quote(name))))
		} else if !errors.Is(err, config.ErrBookmarkExists) {
			app.footerError(err)
		}
		return err
	}
	app.showCmdBar("[::b]bookmark name[::-]", "a short name for this query", func(key tcell.Key) {
		name := strings.TrimSpace(app.cmdBar.GetText())
		app.hideCmdBar()
		if key != tcell.KeyEnter || !errors.Is(save(name, false), config.ErrBookmarkExists) {
			done()
			return
		}
		app.confirmYes(fmt.Sprintf("replace bookmark %s?", strconv.Quote(name)), func(yes bool) {
			if yes {
				_ = save(name, true)
			}
			done()
		})
	})
}

// confirmYes asks a question in the command bar. Only "y" and Enter mean yes.
func (app *App) confirmYes(question string, answer func(yes bool)) {
	app.showCmdBar("[::b]"+tview.Escape(question)+"[::-]", "type y and press Enter", func(key tcell.Key) {
		yes := key == tcell.KeyEnter && strings.EqualFold(strings.TrimSpace(app.cmdBar.GetText()), "y")
		app.hideCmdBar()
		answer(yes)
	})
}

// bookmarkMatch is a bookmark that matches the search text.
type bookmarkMatch struct {
	config.Bookmark
	score     int
	positions []int // matched byte offsets in the lower-case name
}

// searchBookmarks returns the bookmarks whose name matches query, best first.
// An empty query keeps all in saved order.
func searchBookmarks(all []config.Bookmark, query string) []bookmarkMatch {
	var found []bookmarkMatch
	for _, b := range all {
		q, name := strings.ToLower(query), strings.ToLower(b.Name)
		score, positions := fuzzyScore(q, name)
		if at := strings.Index(name, q); at >= 0 && q != "" {
			// The whole text in one piece beats letters spread over the name.
			score, positions = fuzzyScore(q, q)
			score += 100
			for i := range positions {
				positions[i] += at
			}
		}
		if score >= 0 {
			found = append(found, bookmarkMatch{b, score, positions})
		}
	}
	slices.SortStableFunc(found, func(a, b bookmarkMatch) int { return cmp.Compare(b.score, a.score) })
	return found
}

// showBookmarks opens the bookmark list over the SQL editor. load receives the
// chosen query; closed runs when the list is gone.
func (app *App) showBookmarks(load func(sql string), closed func()) {
	path, err := config.BookmarksPath()
	if err != nil {
		app.footerError(err)
		return
	}
	all, err := config.LoadBookmarks(path)
	if err != nil {
		app.footerError(err)
		return
	}
	if len(all) == 0 {
		app.setFooter("[#dcdcaa]No bookmarks yet — Ctrl+S saves the query in the editor[-]")
		return
	}

	input := tview.NewInputField().
		SetLabel(" bookmark ").
		SetLabelColor(colPageTitle).
		SetFieldBackgroundColor(tcell.ColorDefault).
		SetFieldTextColor(tcell.ColorDefault)
	input.SetBackgroundColor(tcell.ColorDefault)
	list := tview.NewTable().SetSelectable(true, false)
	list.SetBackgroundColor(tcell.ColorDefault)
	list.SetSelectedStyle(tcell.StyleDefault.Reverse(true))

	var visible []bookmarkMatch
	populate := func() {
		list.Clear()
		visible = searchBookmarks(all, input.GetText())
		if len(visible) == 0 {
			list.SetCell(0, 0, tview.NewTableCell("  (no matches)").SetTextColor(colMuted).SetSelectable(false))
			return
		}
		for i, b := range visible {
			list.SetCell(i, 0, tview.NewTableCell("  "+highlightMatch(b.Name, b.positions)+"  "))
			list.SetCell(i, 1, tview.NewTableCell(tview.Escape(sqlPreview(b.SQL, 120))).
				SetTextColor(colMuted).SetExpansion(1))
		}
		list.Select(0, 0)
	}
	populate()
	input.SetChangedFunc(func(string) { populate() })

	restoreChrome := app.saveChrome()
	closeList := func() {
		app.pages.RemovePage(pageBookmarks)
		restoreChrome()
		closed()
	}
	input.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		row, _ := list.GetSelection()
		switch event.Key() {
		case tcell.KeyEscape:
			closeList()
		case tcell.KeyEnter:
			if row < len(visible) {
				sql := visible[row].SQL
				closeList()
				load(sql)
			}
		case tcell.KeyUp:
			list.Select(max(row-1, 0), 0)
		case tcell.KeyDown:
			list.Select(max(min(row+1, len(visible)-1), 0), 0)
		case tcell.KeyCtrlD:
			if row >= len(visible) {
				return nil
			}
			name := visible[row].Name
			app.confirmYes(fmt.Sprintf("delete bookmark %s?", strconv.Quote(name)), func(yes bool) {
				app.tv.SetFocus(input)
				if !yes {
					return
				}
				if err := config.DeleteBookmark(path, name); err != nil {
					app.footerError(err)
					return
				}
				all = slices.DeleteFunc(all, func(b config.Bookmark) bool { return b.Name == name })
				populate()
			})
		default:
			return event
		}
		return nil
	})

	page := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(input, 1, 0, true).
		AddItem(list, 0, 1, false)
	app.pages.AddPage(pageBookmarks, page, true, true)
	app.tv.SetFocus(input)
	app.setHeader("Bookmarks", "type to search")
	app.setTooltip(hotkeysBookmarks)
	app.setFooter("")
}

// highlightMatch returns text as tview markup with the matched bytes in blue.
func highlightMatch(text string, positions []int) string {
	var b strings.Builder
	rest := 0 // start of the text not written yet
	for i, r := range text {
		if slices.Contains(positions, i) {
			end := i + utf8.RuneLen(r)
			b.WriteString(tview.Escape(text[rest:i]) + "[#569cd6]" + text[i:end] + "[-]")
			rest = end
		}
	}
	return b.String() + tview.Escape(text[rest:])
}
