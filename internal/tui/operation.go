package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/db"
)

// quickOperation is how long the UI waits for an operation before it goes on
// in the background. Most queries are faster, and keys typed ahead still work.
const quickOperation = 150 * time.Millisecond

// operation is database work in the background. Only the UI goroutine uses its
// fields, except done.
type operation struct {
	cancel    context.CancelFunc
	done      chan struct{} // closed when the work has returned
	label     string
	started   time.Time
	cancelled bool
	asking    bool // a question of the operation is open and gets the keys
}

// runInBackground runs work on its own goroutine, and then finish on the UI
// goroutine. Until then, Esc cancels the work and other keys do nothing. work
// must not touch the UI, except with ask and progress.
func (app *App) runInBackground(label string, work func(stop context.Context), finish func()) {
	stop, cancel := context.WithCancel(context.Background())
	op := &operation{cancel: cancel, done: make(chan struct{}), label: label, started: time.Now()}
	app.op = op
	app.statsWanted.Add(1) // table statistics that still wait are not needed any more
	go func() {
		defer close(op.done)
		work(stop)
	}()
	end := func() {
		cancel()
		app.op = nil
		app.setConnPanel() // the transaction or audit badge may have changed
		finish()
	}

	select {
	case <-op.done:
		end()
		return
	case <-time.After(quickOperation):
	}
	app.showProgress()
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-op.done:
				app.tv.QueueUpdateDraw(end)
				return
			case <-app.quit:
				return
			case <-tick.C:
				app.tv.QueueUpdateDraw(func() {
					if app.op == op {
						app.showProgress()
					}
				})
			}
		}
	}()
}

// showProgress shows the running operation in the footer.
func (app *App) showProgress() {
	op := app.op
	switch {
	case op == nil || op.asking:
	case op.cancelled:
		app.setFooter("[#dcdcaa]Cancelling…[-]")
	default:
		app.setFooter(fmt.Sprintf("[#4ec9b0]%s… %ds[-]  [#6a6a6a]Esc cancels[-]",
			tview.Escape(op.label), int(time.Since(op.started).Seconds())))
	}
}

// progress changes the label of the running operation from its goroutine.
func (app *App) progress(label string) {
	go app.tv.QueueUpdateDraw(func() {
		if app.op != nil {
			app.op.label = label
			app.showProgress()
		}
	})
}

// ask shows a question from the goroutine of an operation and waits for the
// answer. The answer is no when pgview ends first.
func (app *App) ask(q question) bool {
	answer := make(chan bool, 1)
	go app.tv.QueueUpdateDraw(func() {
		op := app.op
		if op == nil {
			answer <- false
			return
		}
		op.asking = true
		app.showQuestion(q, func(yes bool) {
			op.asking = false
			app.showProgress()
			answer <- yes
		})
	})
	select {
	case yes := <-answer:
		return yes
	case <-app.quit:
		return false
	}
}

// typed returns the character of a key press, or 0. EventKey.Rune alone is not
// enough: it is also set for Ctrl with a letter, and for Enter, Tab, and
// Backspace, which are Ctrl+M, Ctrl+I, and Ctrl+H.
func typed(event *tcell.EventKey) rune {
	if event.Key() != tcell.KeyRune {
		return 0
	}
	return event.Rune()
}

// gateKeys sees every key before the focused view.
func (app *App) gateKeys(event *tcell.EventKey) *tcell.EventKey {
	ctrlC := event.Key() == tcell.KeyCtrlC
	if op := app.op; op != nil && !op.asking {
		if ctrlC || event.Key() == tcell.KeyEscape {
			op.cancelled = true
			op.cancel()
			app.showProgress()
		}
		return nil
	}
	if ctrlC {
		app.requestQuit()
		return nil
	}
	return event
}

// requestQuit ends pgview, after a question if a transaction is open. Pressing
// Ctrl+C again at the question quits.
func (app *App) requestQuit() {
	if app.op != nil || app.quitAsked {
		app.tv.Stop()
		return
	}
	app.quitAsked = true
	app.leaveTransaction("quit", func(yes bool) {
		app.quitAsked = false
		if yes {
			app.tv.Stop()
		}
	})
}

// leaveTransaction asks before an open transaction is lost. answer runs at once
// with yes when there is none.
func (app *App) leaveTransaction(what string, answer func(yes bool)) {
	if app.client == nil || !app.client.InTransaction() {
		answer(true)
		return
	}
	if app.cmdBar.HasFocus() {
		app.hideCmdBar()
	}
	focus := app.tv.GetFocus()
	app.confirmYes("a transaction is open and its changes will be lost: "+what+"?", func(yes bool) {
		app.tv.SetFocus(focus)
		answer(yes)
	})
}

// stopOnSignals ends pgview in the normal way when it is told to stop or its
// terminal is closed. The returned function removes the handler.
func (app *App) stopOnSignals() func() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		if _, ok := <-signals; ok {
			app.tv.Stop()
		}
	}()
	return func() {
		signal.Stop(signals)
		close(signals)
	}
}

// shutdown stops a running operation and finishes the audit session, after the
// event loop has ended.
func (app *App) shutdown() {
	app.endOnce.Do(func() { close(app.quit) })
	if app.op != nil {
		app.op.cancel()
		<-app.op.done
		app.op = nil
	}
	app.finishAudit()
}

// inTransaction runs fn in a transaction of its own, or in a savepoint when the
// user has a transaction open. An error of fn undoes its changes.
func inTransaction(s *db.Session, fn func() error) error {
	begin, commit, undo := "BEGIN", "COMMIT", []string{"ROLLBACK"}
	if s.InTransaction() {
		begin, commit = "SAVEPOINT pgview", "RELEASE SAVEPOINT pgview"
		undo = []string{"ROLLBACK TO SAVEPOINT pgview", commit}
	}
	if _, err := s.Query(begin); err != nil {
		return err
	}
	err := fn()
	if err == nil {
		return s.Finish(commit)
	}
	for _, sql := range undo {
		if undoErr := s.Finish(sql); undoErr != nil {
			return errors.Join(err, undoErr)
		}
	}
	return err
}

// queryReadOnly runs a query that cannot change data, not even through a
// function it calls.
func queryReadOnly(s *db.Session, sql string) (result *db.QueryResult, err error) {
	errDone := errors.New("done") // always roll back
	err = inTransaction(s, func() error {
		if _, err := s.Query("SET TRANSACTION READ ONLY"); err != nil {
			return err
		}
		if result, err = s.Query(sql); err != nil {
			return err
		}
		return errDone
	})
	if errors.Is(err, errDone) {
		return result, nil
	}
	return nil, err
}
