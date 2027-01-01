package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/db"
)

const pageConfirm = "confirm"

// hasWhere reports whether the statement itself has a WHERE clause.
func (st sqlStatement) hasWhere() bool {
	for _, t := range st.toks {
		if t.depth == 0 && t.is("WHERE") {
			return true
		}
	}
	return false
}

// planNode is the part of EXPLAIN (FORMAT JSON) output that estimates rows.
type planNode struct {
	NodeType     string     `json:"Node Type"`
	Relationship string     `json:"Parent Relationship"`
	Rows         float64    `json:"Plan Rows"`
	Plans        []planNode `json:"Plans"`
}

// parsePlanRows returns how many rows a write is estimated to change, or -1.
// A ModifyTable node reports the rows it returns, which is 0 without
// RETURNING, so the rows of its input count.
func parsePlanRows(explain string) int64 {
	var plans []struct{ Plan planNode }
	if err := json.Unmarshal([]byte(explain), &plans); err != nil || len(plans) == 0 {
		return -1
	}
	plan := plans[0].Plan
	if plan.NodeType != "ModifyTable" {
		return int64(plan.Rows)
	}
	if len(plan.Plans) == 0 {
		return -1
	}
	rows := 0.0
	for _, p := range plan.Plans {
		if p.Relationship != "InitPlan" && p.Relationship != "SubPlan" {
			rows += p.Rows
		}
	}
	return int64(rows)
}

// defaultConfirmThreshold is the built-in row-count gate when no config is set.
const defaultConfirmThreshold = 50

// errNotConfirmed reports that the user did not want a write to run.
var errNotConfirmed = errors.New("not confirmed")

// unknownRows stands for a number of rows that is not known.
const unknownRows = -1

// question asks whether a write should run.
type question struct {
	title string
	sql   string
	rows  int64
	// changed is set when rows is the real number, and the write has run but is
	// not committed. Otherwise it is an estimate.
	changed bool
}

// estimateRows asks the planner how many rows a statement will change, or
// returns unknownRows. Only this one statement is sent: EXPLAIN covers the first
// one, and the server would run all others.
func estimateRows(s *db.Session, stmt sqlStatement) int64 {
	var result *db.QueryResult
	explain := func() (err error) {
		result, err = s.Query("EXPLAIN (FORMAT JSON) " + stmt.text)
		return err
	}
	var err error
	if s.InTransaction() {
		err = inTransaction(s, explain) // an error must not end the transaction of the user
	} else {
		err = explain()
	}
	if err != nil || len(result.Rows) == 0 || len(result.Rows[0]) == 0 {
		return unknownRows
	}
	return parsePlanRows(result.Rows[0][0])
}

// confirmWrite decides what has to be confirmed before the statements run. It
// returns false when the user says no. check is for execAudited: it asks again
// when the real number of rows is above the limit, unless the user has already
// agreed to about as many.
func (app *App) confirmWrite(s *db.Session, query string, stmts []sqlStatement, again bool) (check func(rows int) error, ok bool) {
	threshold := app.dmlConfirmThreshold
	if threshold == 0 && !again {
		return nil, true
	}
	var writes []sqlStatement
	for _, st := range stmts {
		// DDL has no rows to count and has never been confirmed.
		if st.kind != "" && (st.kind != kindDDL || again) {
			writes = append(writes, st)
		}
	}
	if len(writes) == 0 {
		return nil, true
	}

	first := writes[0]
	q := question{sql: query, rows: unknownRows}
	limit := int64(threshold)
	if threshold < 0 {
		limit = defaultConfirmThreshold
	}
	agreed := limit // number of rows that needs no further question
	switch {
	case len(stmts) > 1:
		q.title = fmt.Sprintf("%d statements at once — pgview cannot tell how many rows they change", len(stmts))
	case first.kind == kindTruncate:
		q.title = "TRUNCATE — deletes all rows"
	case !first.countable:
		q.title = first.kind + " — pgview cannot tell how many rows it changes"
	case (first.kind == "UPDATE" || first.kind == "DELETE") && !first.hasWhere():
		q.title = "No WHERE clause — full table write"
		q.rows = estimateRows(s, first)
	default:
		q.rows = estimateRows(s, first)
		if threshold < 0 || q.rows > limit {
			q.title = "High-impact DML"
			agreed = max(limit, 2*q.rows) // an estimate is never exact
		}
		if q.title == "" && !again {
			break
		}
	}
	if again {
		q.title = "This runs the write again"
	}
	if q.title != "" {
		if !app.ask(q) {
			return nil, false
		}
		if q.rows == unknownRows || !first.hasWhere() && first.kind != "INSERT" && first.kind != "MERGE" {
			return nil, true // agreed to any number
		}
	}
	if threshold == 0 {
		return nil, true
	}
	return func(rows int) error {
		if int64(rows) <= agreed {
			return nil
		}
		if !app.ask(question{title: "More rows than the limit — not committed yet", sql: query, rows: int64(rows), changed: true}) {
			return errNotConfirmed
		}
		return nil
	}, true
}

// executeWithGuards runs SQL from the editor. Statements that change many rows,
// or an unknown number, have to be confirmed. again is set when the user
// repeats a query, which always needs a confirmation for a write.
func (app *App) executeWithGuards(query string, again bool) { app.runSQL(query, true, again) }

// showQuestion displays q in a modal overlay. The user must type "confirm" and
// press Enter to proceed; Esc means no.
func (app *App) showQuestion(q question, answer func(yes bool)) {
	const confirmWord = "confirm"
	rowsText := fmt.Sprintf("[#f44747::b]%d[-::-]", q.rows)
	if q.rows < 0 {
		rowsText = "[#6a6a6a]unknown[-]"
	}
	rowsLabel, hint := "Estimated rows affected:", ""
	if q.changed {
		rowsLabel, hint = "Rows changed:", "  [#6a6a6a]They stay locked for others until you answer. Esc rolls back.[-]"
	}

	newLine := func(text string) *tview.TextView {
		tv := tview.NewTextView().SetDynamicColors(true).SetText(text)
		tv.SetBackgroundColor(tcell.ColorDefault)
		return tv
	}

	input := tview.NewInputField().
		SetLabel("  ▏").
		SetFieldWidth(len(confirmWord) + 6).
		SetFieldBackgroundColor(tcell.ColorDefault).
		SetFieldTextColor(tcell.ColorDefault).
		SetLabelColor(colPageTitle)
	input.SetBackgroundColor(tcell.ColorDefault)

	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(newLine(""), 1, 0, false).
		AddItem(newLine(fmt.Sprintf("  [#dc3c3c::b]⚠  %s[-::-]", tview.Escape(q.title))), 1, 0, false).
		AddItem(newLine(""), 1, 0, false).
		AddItem(newLine(fmt.Sprintf("  [#569cd6]%s[-]", tview.Escape(sqlPreview(q.sql, 80)))), 1, 0, false).
		AddItem(newLine(""), 1, 0, false).
		AddItem(newLine(fmt.Sprintf("  %s  %s", rowsLabel, rowsText)), 1, 0, false).
		AddItem(newLine(hint), 1, 0, false).
		AddItem(newLine(fmt.Sprintf("  Type [#569cd6::b]%s[-] and press Enter to proceed, or Esc to abort", confirmWord)), 1, 0, false).
		AddItem(input, 1, 0, true).
		AddItem(newLine(""), 1, 0, false)
	box.SetBackgroundColor(tcell.ColorDefault)

	// Centre the box; nil items are transparent spacers in tview.
	modal := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(nil, 0, 1, false).
			AddItem(box, 11, 0, true).
			AddItem(nil, 0, 1, false), 90, 0, true).
		AddItem(nil, 0, 1, false)

	app.pages.AddPage(pageConfirm, modal, true, true)
	app.tv.SetFocus(input)
	app.setFooter(fmt.Sprintf("[#f44747]⚠ Type [::b]%s[-][#f44747] then Enter to proceed, Esc to abort[-]", confirmWord))

	input.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			if !strings.EqualFold(strings.TrimSpace(input.GetText()), confirmWord) {
				app.setFooter(fmt.Sprintf("[#f44747]Must type exactly: %s[-]", confirmWord))
				return nil
			}
			app.pages.RemovePage(pageConfirm)
			app.setFooter("")
			app.tv.SetFocus(app.pages)
			answer(true)
			return nil
		case tcell.KeyEscape:
			app.pages.RemovePage(pageConfirm)
			app.setFooter("")
			app.tv.SetFocus(app.pages)
			answer(false)
			return nil
		}
		return event
	})
}
