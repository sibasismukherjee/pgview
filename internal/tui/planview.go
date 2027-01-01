package tui

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/db"
)

const pagePlan = "plan"

// A step is slow when it takes at least this share of the total time, and is
// not negligible in absolute terms.
const (
	slowShare = 0.25
	slowMinMs = 1.0
)

// explainSQL returns the EXPLAIN statement for query, or why there is none.
// Everything after a semicolon would really run, so only a single statement is
// accepted. With analyze the query itself runs, so it must not be a write.
func explainSQL(query string, analyze bool) (string, error) {
	toks := tokenizeSQL(query)
	for i, t := range toks {
		if t.text == ";" {
			if i < len(toks)-1 {
				return "", errors.New("only one statement can be explained at a time")
			}
			query, toks = query[:t.start], toks[:i]
		}
	}
	if len(toks) == 0 {
		return "", errors.New("nothing to explain: the editor is empty")
	}
	if toks[0].is("EXPLAIN") {
		return "", errors.New("the query already starts with EXPLAIN: run it with Ctrl+E")
	}
	if !analyze {
		// With options in parentheses, an ANALYZE at the start of query is a
		// syntax error. After a plain EXPLAIN it would run the statement.
		return "EXPLAIN (FORMAT TEXT) " + query, nil
	}
	if dmlStmtType(query) != "" || changesDatabase(query) {
		return "", errors.New("not run: ANALYZE executes the statement, and this one changes the database")
	}
	return "EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) " + query, nil
}

// runExplain runs an EXPLAIN statement. ANALYZE runs in a read-only
// transaction, so that a function called by the query cannot change data.
func (app *App) runExplain(sql string, analyze bool) (*db.QueryResult, error) {
	if !analyze {
		return app.client.Query(sql)
	}
	if app.client.InTransaction() {
		return nil, errors.New("not run: finish the open transaction first (COMMIT or ROLLBACK)")
	}
	if _, err := app.client.Query("BEGIN READ ONLY"); err != nil {
		return nil, err
	}
	result, err := app.client.Query(sql)
	_, endErr := app.client.Query("ROLLBACK")
	if err == nil {
		err = endErr
	}
	return result, err
}

// showPlan shows the query plan over the SQL editor. closed runs when the user
// leaves it.
func (app *App) showPlan(query string, closed func()) {
	if _, err := explainSQL(query, false); err != nil {
		app.footerError(err)
		return
	}
	view := tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	view.SetBackgroundColor(tcell.ColorDefault)
	restoreChrome := app.saveChrome()

	show := func(analyze bool) {
		sql, err := explainSQL(query, analyze)
		if err != nil {
			app.footerError(err)
			return
		}
		app.setFooter("[#4ec9b0]Running…[-]")
		app.tv.ForceDraw()

		start := time.Now()
		result, err := app.runExplain(sql, analyze)
		rec := audit.Record{Type: audit.StmtSelect, SQL: sql, Duration: time.Since(start), Rows: -1, Err: err}
		rec.Schema, rec.Table = statementTable(query)
		app.logAudit(rec)
		app.setFooter("")

		subtitle := "estimate — the query has not run"
		if analyze {
			subtitle = "measured — the query has run"
		}
		body := ""
		if err != nil {
			subtitle = "[#f44747]error"
			body = "[#f44747]" + tview.Escape(err.Error()) + "[-]"
		} else {
			lines := make([]string, len(result.Rows))
			for i, row := range result.Rows {
				lines[i] = row[0]
			}
			body = renderPlan(lines)
		}
		app.setHeader("Query Plan", subtitle)
		view.SetText(sqlBarText(query) + "\n\n" + body).ScrollToBeginning()
	}

	view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyEscape:
			app.pages.RemovePage(pagePlan)
			restoreChrome()
			closed()
			return nil
		case event.Rune() == 'a':
			show(true)
			return nil
		}
		return event
	})
	app.pages.AddPage(pagePlan, view, true, true)
	app.tv.SetFocus(view)
	app.setTooltip(hotkeysPlan)
	show(false)
}

// planStep is one node line of a text plan.
type planStep struct {
	line   int
	indent int     // column where the node name starts
	total  float64 // ms, all loops, including the steps below
	self   float64 // ms, without the steps below
}

var (
	rePlanNode = regexp.MustCompile(`^(\s*(?:->\s+)?)(\S.*?)(\s+\(cost=[^)]*\))(.*)$`)
	reActual   = regexp.MustCompile(`\(actual time=[\d.]+\.\.([\d.]+) .*?loops=(\d+)\)`)
)

// slowSteps returns the plan lines that take a large share of the time. The
// time in a plan includes the steps below, so that is subtracted first.
func slowSteps(lines []string) map[int]bool {
	var steps []planStep
	var open []int // steps whose children are being read, outermost first
	for i, line := range lines {
		m := rePlanNode.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		s := planStep{line: i, indent: len(m[1])}
		if t := reActual.FindStringSubmatch(m[4]); t != nil {
			ms, _ := strconv.ParseFloat(t[1], 64)
			loops, _ := strconv.ParseFloat(t[2], 64)
			s.total = ms * loops
		}
		s.self = s.total
		for len(open) > 0 && steps[open[len(open)-1]].indent >= s.indent {
			open = open[:len(open)-1]
		}
		if len(open) > 0 {
			steps[open[len(open)-1]].self -= s.total
		}
		steps = append(steps, s)
		open = append(open, len(steps)-1)
	}

	sum := 0.0
	for _, s := range steps {
		sum += max(s.self, 0)
	}
	slow := map[int]bool{}
	for _, s := range steps {
		if s.self >= slowMinMs && s.self >= slowShare*sum {
			slow[s.line] = true
		}
	}
	return slow
}

// renderPlan colours a text plan: index scans green, sequential scans orange,
// other steps yellow, and the measured time of slow steps red.
func renderPlan(lines []string) string {
	slow := slowSteps(lines)
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		m := rePlanNode.FindStringSubmatch(line)
		if m == nil {
			fmt.Fprintf(&b, " [#969696]%s[-]", tview.Escape(line))
			continue
		}
		color := "#dcdcaa"
		switch {
		case strings.Contains(m[2], "Seq Scan"):
			color = "#be6432"
		case strings.Contains(m[2], "Index") || strings.Contains(m[2], "Bitmap Heap Scan"):
			color = "#5aa03c"
		}
		timing := "[#969696]" + tview.Escape(m[4]) + "[-]"
		if slow[i] {
			timing = "[#f44747::b]" + tview.Escape(m[4]) + "  ◀ slow[-::-]"
		}
		fmt.Fprintf(&b, " [#6a6a6a]%s[-][%s::b]%s[-::-][#6a6a6a]%s[-]%s",
			m[1], color, tview.Escape(m[2]), tview.Escape(m[3]), timing)
	}
	return b.String()
}
