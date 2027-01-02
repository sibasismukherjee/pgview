package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/db"
	"github.com/sibasismukherjee/pgview/internal/export"
)

// showExportPrompt opens a two-step cmdBar flow:
//  1. Ask for format: csv or json
//  2. Ask for file path (pre-filled with a timestamped default)
//
// Triggered by 'E' (Shift+E) in the data view.
func (app *App) showExportPrompt() {
	if app.sqlResult == nil && (app.exportSQL == "" || !app.dataIsTable) || app.sqlResult != nil && len(app.sqlResult.Columns) == 0 {
		app.setFooter("[#f44747]nothing to export[-]")
		return
	}

	// Step 1 — format.
	app.cmdBar.
		SetLabel(" [::b]export format[::-] ").
		SetPlaceholder("csv / json").
		SetText("").
		SetDoneFunc(func(key tcell.Key) {
			if key != tcell.KeyEnter {
				app.hideCmdBar()
				return
			}
			format := strings.ToLower(strings.TrimSpace(app.cmdBar.GetText()))
			if format != "csv" && format != "json" {
				app.setFooter("[#f44747]unknown format — type csv or json[-]")
				app.hideCmdBar()
				return
			}
			app.hideCmdBar()
			app.showExportPathPrompt(format)
		})
	app.tv.SetFocus(app.cmdBar)
}

// showExportPathPrompt opens the second cmdBar step, pre-filled with a default path.
func (app *App) showExportPathPrompt(format string) {
	defaultPath := app.defaultExportPath(format)

	app.cmdBar.
		SetLabel(" [::b]export to[::-] ").
		SetPlaceholder(defaultPath).
		SetText(defaultPath).
		SetDoneFunc(func(key tcell.Key) {
			if key != tcell.KeyEnter {
				app.hideCmdBar()
				return
			}
			path := strings.TrimSpace(app.cmdBar.GetText())
			if path == "" {
				path = defaultPath
			}
			app.hideCmdBar()
			app.confirmExport(format, path)
		})
	app.tv.SetFocus(app.cmdBar)
}

// defaultExportPath returns a sensible default file path for the export.
func (app *App) defaultExportPath(format string) string {
	home, _ := os.UserHomeDir()
	// A table name can contain characters that a file name cannot.
	table := strings.Map(func(r rune) rune {
		if strings.ContainsRune("./\\:*?\"<>|", r) || unicode.IsSpace(r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, app.curTable)
	if table == "" || app.sqlResult != nil {
		table = "query"
	}
	ts := time.Now().Format("20060102_150405")
	return filepath.Join(home, fmt.Sprintf("export_%s_%s.%s", table, ts, format))
}

// confirmExport asks before an export replaces a file.
func (app *App) confirmExport(format, path string) {
	// Expand leading ~
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, path[2:])
	}
	if _, err := os.Stat(path); err != nil { // does not exist, or cannot be written anyway
		app.doExport(format, path, false)
		return
	}
	app.confirmYes("replace the file "+path+"?", func(yes bool) {
		if !yes {
			app.setFooter("[#dcdcaa]Export cancelled, the file was not changed[-]")
			return
		}
		app.doExport(format, path, true)
	})
}

// doExport writes all rows to path and shows a confirmation or error in the
// footer. For a table, it queries again without LIMIT, in a read-only
// transaction. For a SQL result, it writes the rows on the screen: running the
// statement again could change data once more.
func (app *App) doExport(format, path string, replace bool) {
	result, sql := app.sqlResult, app.exportSQL
	rec := audit.Record{Type: audit.StmtExport, SQL: sql}
	if result != nil {
		rec.SQL = app.lastSQL
		rec.Schema, rec.Table = statementTable(rec.SQL)
	} else {
		rec.Schema, rec.Table = splitTable(app.curTable)
	}

	var err error
	app.runInBackground("Exporting", func(stop context.Context) {
		query := func() {
			start := time.Now()
			err = app.client.Exclusive(stop, func(s *db.Session) (err error) {
				result, err = queryReadOnly(s, sql)
				return err
			})
			rec.Rows, rec.Err, rec.Duration = -1, err, time.Since(start)
			if err == nil {
				rec.Rows = len(result.Rows)
			}
			app.logAudit(rec)
		}
		if result != nil {
			rec.Rows = len(result.Rows)
			app.logAudit(rec)
		} else {
			query()
			// Retry once: the first attempt often leaves the data in the server's
			// cache.
			var timeout *db.TimeoutError
			if errors.As(err, &timeout) && !timeout.ConnClosed {
				app.progress(fmt.Sprintf("Export timed out after %s — retrying once", db.FormatTimeout(timeout.Limit)))
				query()
			}
			if err != nil {
				return
			}
		}
		err = writeExport(format, path, replace, result)
	}, func() {
		switch {
		case errors.Is(err, db.ErrCancelled):
			app.setFooter("[#dcdcaa]Export cancelled[-]")
		case err != nil:
			app.footerError(fmt.Errorf("export failed: %w", err))
		case result.Truncated:
			app.setFooter(fmt.Sprintf("[#dcdcaa]Exported only the first %d rows, the result has more (sql_row_limit): %s[-]", len(result.Rows), tview.Escape(path)))
		default:
			app.setFooter(fmt.Sprintf("[#4ec9b0]Exported %d rows to %s[-]", len(result.Rows), tview.Escape(path)))
		}
	})
}

// writeExport writes a result to a file. Without replace, an existing file is
// an error, also if it appeared after the question.
func writeExport(format, path string, replace bool, result *db.QueryResult) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if replace {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o666)
	if err != nil {
		return err
	}
	if format == "json" {
		err = export.WriteJSON(f, result.Columns, result.ColumnOIDs, result.Rows)
	} else {
		err = export.WriteCSV(f, result.Columns, result.Rows)
	}
	return errors.Join(err, f.Close())
}
