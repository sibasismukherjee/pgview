package tui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/db"
)

const (
	pageTableList = "tables"
	pageData      = "data"
	pageDescribe  = "describe" // kept for backward-compat with tests
	pageSchema    = "schema"
)

// App holds the entire TUI state.
type App struct {
	tv     *tview.Application
	pages  *tview.Pages
	client *db.Client

	connPanel  *tview.TextView // left column — connection info
	hintBar    *tview.TextView // middle column — hotkeys for current view
	infoBar    *tview.TextView // right column — page title + table stats
	headerBar  *tview.Flex     // the three columns above
	width      int             // of the window, see fitHeader
	lastDMLBar *tview.TextView // persistent last-DML summary strip
	footer     *tview.TextView // bottom strip — transient messages only
	cmdBar     *tview.InputField
	layout     *tview.Flex

	infoLine1 string // current infoBar row 1 (set by setHeader, read by setInfoStats)

	// Current state
	dbName   string
	dbUser   string
	dbHost   string    // host:port extracted from DSN
	curTable string    // "schema.table" currently viewed/selected
	lastSQL  string    // last executed query (for \tune)
	grid     gridState // filters, sort order, and page of the data view
	dataCol  int       // current column of the data view

	// View widgets (created once, reused)
	tableListWidget *tview.Table
	dataWidget      *tview.Table
	sqlBarView      *tview.TextView // shows the SQL that produced the current result
	chipsView       *tview.TextView // shows the filters added with F
	dataPageFlex    *tview.Flex     // wraps sqlBarView, chipsView, and dataWidget; registered as pageData

	// Schema browser (4-tab panel, opened with 'd')
	schemaFlex   *tview.Flex
	schemaTabBar *tview.TextView
	schemaInner  *tview.Pages
	schemaColsT  *tview.Table
	schemaIdxsT  *tview.Table
	schemaConsT  *tview.Table
	schemaDDLV   *tview.TextView
	schemaTabIdx int

	sqlHistory   []string          // most-recent-first; capped at 50
	tableColumns []columnInfo      // columns of curTable, populated on first load
	dataIsTable  bool              // the data view shows curTable, not a SQL result
	tableInfo    *db.Table         // summary of curTable, loaded with its first page
	exportSQL    string            // query of curTable without LIMIT and OFFSET
	sqlResult    *db.QueryResult   // result in the data view if it is not a table
	sqlResults   []*db.QueryResult // results of all statements; sqlResult is one of them
	sqlDraft     string            // text of the SQL editor that has not run

	dataRowCount int  // number of rows on the current page
	dataHasNext  bool // there is another page

	op          *operation   // running database work, or nil
	statsWanted atomic.Int64 // changes when the statistics in the background are outdated
	quitAsked   bool
	quit        chan struct{} // closed when the event loop has ended
	endOnce     sync.Once

	// Audit / restore logging (issues #28 #29)
	auditMode           bool
	auditLogger         *audit.Logger
	restoreLogger       *audit.RestoreLogger
	auditDir            string // directory for log files; "" = ~/.pgview/sessions/
	version             string
	dmlConfirmThreshold int // 0 = disabled, -1 = always confirm, default 50

	cfg            Config
	auditOnConnect bool           // start auditing with the first connection (-audit)
	auditSummaries []auditSummary // finished audit sessions, printed on exit
	fatal          error          // why pgview cannot go on
	// Entries for the restore file that wait for the commit of a transaction that
	// the user has opened. Only used while the connection is held, see db.Session.
	pending []pendingUndo
}

// auditSummary describes one finished audit session.
type auditSummary struct {
	auditPath, restorePath string
	undoCommand            string
	dmlCount               int
}

// Run initialises and starts the TUI. Blocks until the user quits, then closes
// the active connection. A nil client opens the connection picker first.
// cfg supplies the DML confirmation threshold and audit log directory from
// config/flags/env. auditEnabled pre-enables audit mode as if the user pressed
// Ctrl+A at startup (equivalent to -audit flag or PGVIEW_AUDIT=1 env var). The
// error says that auditing was asked for but could not start.
func Run(client *db.Client, version string, cfg Config, auditEnabled bool) error {
	app := newApp(client, version, cfg, auditEnabled)
	ignoreSignals := app.stopOnSignals()
	defer ignoreSignals()
	if app.fatal == nil {
		if err := app.tv.Run(); err != nil {
			fmt.Printf("TUI error: %v\n", err)
		}
	}
	app.shutdown()
	if app.client != nil {
		app.client.Close()
	}
	for _, s := range app.auditSummaries {
		printAuditSummary(s)
	}
	return app.fatal
}

// newApp builds the UI and opens its first page, ready for app.tv.Run.
func newApp(client *db.Client, version string, cfg Config, auditEnabled bool) *App {
	app := &App{
		tv:                  tview.NewApplication(),
		pages:               tview.NewPages(),
		version:             version,
		dmlConfirmThreshold: cfg.DMLConfirmThreshold,
		auditDir:            cfg.AuditDir,
		auditOnConnect:      auditEnabled,
		cfg:                 cfg,
		quit:                make(chan struct{}),
	}
	app.buildLayout()
	app.tv.SetInputCapture(app.gateKeys)
	if client == nil {
		app.setConnPanel()
		app.showConnections()
	} else {
		client.SetQueryTimeout(cfg.QueryTimeout)
		app.useClient(client, client.CurrentDB(), client.CurrentUser())
	}
	app.tv.SetRoot(app.layout, true).EnableMouse(true)
	app.setupMouseCapture()
	return app
}

// useClient makes client the active connection and shows its table list. State
// belonging to the previous connection is dropped, except the SQL history. An
// active audit session is finished and a new one started, so that a restore
// file never mixes statements from two databases.
func (app *App) useClient(client *db.Client, dbName, dbUser string) {
	required := app.auditOnConnect
	audited := app.auditMode || required
	app.auditOnConnect = false
	app.finishAudit()

	if app.client != nil {
		go app.client.CloseWhenIdle() // table stats may still be loading
	}
	app.client = client
	app.dbName = dbName
	app.dbUser = dbUser
	app.dbHost = "?"
	if u, err := url.Parse(client.DSN); err == nil && u.Host != "" {
		app.dbHost = u.Host
	}

	app.curTable = ""
	app.lastSQL = ""
	app.exportSQL = ""
	app.sqlResult, app.sqlResults = nil, nil
	app.dataIsTable = false
	app.pending = nil
	app.resetGrid()
	app.dataRowCount = 0
	app.lastDMLBar.SetText("")

	app.setConnPanel()
	app.showTableList()
	if audited {
		err := app.startAudit() // last, so that its footer message stays visible
		if err != nil && required {
			app.fatal = fmt.Errorf("audit mode could not start: %w", err)
			app.tv.Stop()
		}
	}
}

// printAuditSummary writes a formatted exit banner to stdout after the TUI
// releases the terminal. ANSI colours are used directly; tview is no longer
// running at this point so the terminal is back in normal mode.
func printAuditSummary(s auditSummary) {
	const (
		reset  = "\033[0m"
		bold   = "\033[1m"
		dim    = "\033[2m"
		yellow = "\033[33m"
		cyan   = "\033[36m"
		green  = "\033[32m"
		red    = "\033[31m"
	)

	dmlColor := green
	if s.dmlCount > 0 {
		dmlColor = yellow
	}

	fmt.Printf("\n%s%s● pgview — audit session saved%s\n", bold, yellow, reset)
	fmt.Printf("  %s%d DML statement(s) logged%s\n", dmlColor, s.dmlCount, reset)
	fmt.Printf("\n  %sAudit log%s\n  %s%s%s\n", dim, reset, cyan, s.auditPath, reset)
	if s.restorePath != "" {
		fmt.Printf("\n  %sRestore SQL%s\n  %s%s%s\n", dim, reset, cyan, s.restorePath, reset)
		fmt.Printf("\n  %sTo undo all changes (run in reverse):%s\n", dim, reset)
		fmt.Printf("  %s%s%s\n\n", dim, s.undoCommand, reset)
	} else {
		fmt.Println()
	}
}

// activeTable returns the table widget for the current front page, or nil
// when the front page is not a plain table view (e.g. SQL editor, cell popup).
func (app *App) activeTable() *tview.Table {
	name, _ := app.pages.GetFrontPage()
	switch name {
	case pageTableList:
		return app.tableListWidget
	case pageData:
		return app.dataWidget
	case pageSchema:
		return app.schemaActiveTable()
	}
	return nil
}

// setupMouseCapture installs the global mouse scroll handler.
//
// Vertical scroll (wheel up/down, two-finger swipe) moves the row selection;
// the viewport tracks the selection so it works regardless of how many rows
// are visible. Horizontal scroll (wheel left/right, two-finger horizontal
// swipe) shifts the column offset so wide tables can be panned without using
// arrow keys.
func (app *App) setupMouseCapture() {
	app.tv.SetMouseCapture(func(event *tcell.EventMouse, action tview.MouseAction) (*tcell.EventMouse, tview.MouseAction) {
		if app.op != nil {
			return nil, action // as for keys, see gateKeys
		}
		t := app.activeTable()
		if t == nil {
			return event, action
		}
		switch action {
		case tview.MouseScrollUp:
			row, col := t.GetSelection()
			if row > 1 {
				t.Select(row-1, col)
			} else if row == 0 {
				// nothing selected yet — initialise to first data row
				t.Select(1, col)
			}
			return nil, action
		case tview.MouseScrollDown:
			row, col := t.GetSelection()
			if row < t.GetRowCount()-1 {
				t.Select(row+1, col)
			}
			return nil, action
		case tview.MouseScrollLeft:
			rOff, cOff := t.GetOffset()
			if cOff > 0 {
				t.SetOffset(rOff, cOff-1)
			}
			return nil, action
		case tview.MouseScrollRight:
			rOff, cOff := t.GetOffset()
			t.SetOffset(rOff, cOff+1)
			return nil, action
		}
		return event, action
	})
}

// buildLayout assembles the root flex:
// headerBar (connPanel | hintBar | infoBar) | pages | cmdBar | footer.
//
// The 2-row headerBar replaces the old 4-row topArea + 2-row tooltip,
// saving 4 rows of vertical space for content.
func (app *App) buildLayout() {
	// Left column — connection info (flex, wraps on narrow terminals).
	app.connPanel = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft).
		SetWrap(false)
	app.connPanel.SetBackgroundColor(tcell.ColorDefault)
	app.connPanel.SetTextColor(colTooltipFg)

	// Middle column — hotkeys for the current view (transparent, flex).
	app.hintBar = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft).
		SetWordWrap(true).
		SetWrap(true)
	app.hintBar.SetBackgroundColor(tcell.ColorDefault)
	app.hintBar.SetTextColor(colTooltipFg)

	// Right column — page title + table stats (transparent, flex).
	app.infoBar = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft).
		SetWordWrap(true).
		SetWrap(true)
	app.infoBar.SetBackgroundColor(tcell.ColorDefault)
	app.infoBar.SetTextColor(colInfoFg)

	app.headerBar = tview.NewFlex().
		SetDirection(tview.FlexColumn).
		AddItem(app.connPanel, 0, 1, false).
		AddItem(app.hintBar, 0, 3, false).
		AddItem(app.infoBar, 0, 2, false)

	app.lastDMLBar = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft).
		SetWordWrap(false).
		SetWrap(false)
	app.lastDMLBar.SetBackgroundColor(tcell.ColorDefault)
	app.lastDMLBar.SetTextColor(colMuted)

	app.footer = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft)
	app.footer.SetBackgroundColor(tcell.ColorDefault)
	app.footer.SetTextColor(colFooterFg)

	app.cmdBar = tview.NewInputField().
		SetFieldBackgroundColor(tcell.ColorDefault).
		SetFieldTextColor(tcell.ColorDefault).
		SetLabelColor(colPageTitle)
	app.cmdBar.SetBackgroundColor(tcell.ColorDefault)

	app.layout = tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(app.headerBar, 5, 0, false).
		AddItem(app.pages, 0, 1, true).
		AddItem(app.cmdBar, 1, 0, false).
		AddItem(app.lastDMLBar, 1, 0, false).
		AddItem(app.footer, 1, 0, false)

	app.hideCmdBar()
	app.tv.SetBeforeDrawFunc(func(screen tcell.Screen) bool {
		width, _ := screen.Size()
		app.fitHeader(width)
		return false
	})
}

// connPanelMin is enough for the logo with the longest badge.
const connPanelMin = 20

// fitHeader adapts the connection panel to the width of the window.
func (app *App) fitHeader(width int) {
	if width == app.width {
		return
	}
	app.width = width
	app.headerBar.ResizeItem(app.connPanel, app.connPanelWidth(), 0)
	app.setConnPanel()
}

func (app *App) connPanelWidth() int { return max(app.width/6, connPanelMin) }

// shorten cuts text in the middle, so that it has at most width characters. The
// start and the end of a host name both matter.
func shorten(text string, width int) string {
	runes := []rune(text)
	if len(runes) <= width {
		return text
	}
	head := width / 2
	return string(runes[:head]) + "…" + string(runes[len(runes)-(width-head-1):])
}

// ── Header / tooltip / footer helpers ────────────────────────────────────────

// setHeader writes the page title (and optional subtitle) to infoBar row 1
// and clears row 2. Call setInfoStats separately to populate row 2.
func (app *App) setHeader(pageTitle, subtitle string) {
	if subtitle != "" {
		app.infoLine1 = fmt.Sprintf("\n [#569cd6::b]%s[-]  [#6a6a6a]%s[-]", pageTitle, subtitle)
	} else {
		app.infoLine1 = fmt.Sprintf("\n [#569cd6::b]%s[-]", pageTitle)
	}
	app.infoBar.SetText(app.infoLine1)
}

// setConnPanel shows the logo with the audit and transaction badges, and below
// it the user and database, and the host. Each has its own row, so that none of
// them can push another one out of view.
func (app *App) setConnPanel() {
	who, host := app.dbUser+"@"+app.dbName, app.dbHost
	if app.client == nil {
		who, host = "not connected", ""
	}
	if app.width > 0 {
		who, host = shorten(who, app.connPanelWidth()-1), shorten(host, app.connPanelWidth()-1)
	}
	app.connPanel.SetText(fmt.Sprintf(
		" [#569cd6]┌─╮[#00a080]╭─╮[-]%s\n [#569cd6]├─╯[#00a080]│ ╰╮[-] [white::b]view[-::-]\n [#569cd6]╵  [#00a080]└──╯[-]%s\n [#969696]%s[-]\n [#969696]%s[-]",
		app.auditBadge(), app.transactionBadge(), tview.Escape(who), tview.Escape(host),
	))
}

func (app *App) setTooltip(hotkeys string) {
	app.hintBar.SetText(hotkeys)
}

// setInfoStats writes table stats to infoBar row 2 without disturbing row 1.
// Pass "" to clear row 2 (e.g. when navigating to a view with no stats).
func (app *App) setInfoStats(stats string) {
	if stats == "" {
		app.infoBar.SetText(app.infoLine1)
	} else {
		app.infoBar.SetText(app.infoLine1 + "\n " + stats)
	}
}

func (app *App) setFooter(msg string) {
	if msg == "" {
		app.footer.SetText("")
		return
	}
	app.footer.SetText(" " + msg)
}

// footerError shows the first line of err in the footer.
func (app *App) footerError(err error) {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	app.setFooter("[#f44747]" + tview.Escape(msg) + "[-]")
}

// ── Table stats helpers ──────────────────────────────────────────────────────

func fmtCount(n int64) string {
	if n < 0 {
		return "?"
	}
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

// ── CmdBar (filter / SQL / AI input bar) ────────────────────────────────────

func (app *App) showCmdBar(label, placeholder string, done func(key tcell.Key)) {
	app.cmdBar.SetLabel(" " + label + " ").
		SetPlaceholder(placeholder).
		SetText("").
		SetDoneFunc(done)
	app.tv.SetFocus(app.cmdBar)
}

func (app *App) hideCmdBar() {
	app.cmdBar.SetLabel("").SetText("").SetPlaceholder("").SetMaskCharacter(0)
	app.cmdBar.SetInputCapture(nil)
	app.tv.SetFocus(app.pages)
}

// ── Navigation helpers ───────────────────────────────────────────────────────

func (app *App) switchPage(name string) {
	app.pages.SwitchToPage(name)
	app.tv.SetFocus(app.pages)
	app.hideCmdBar()
}

func (app *App) globalKeys(event *tcell.EventKey) *tcell.EventKey {
	switch event.Key() {
	case tcell.KeyCtrlA:
		app.toggleAuditMode()
		return nil
	case tcell.KeyCtrlN:
		app.showConnections()
		return nil
	}
	switch typed(event) {
	case ':':
		app.showCommandPrompt()
		return nil
	case '?':
		app.showHelp()
		return nil
	}
	return event
}

// showCommandPrompt reads a ':' command, vim-style.
func (app *App) showCommandPrompt() {
	app.showCmdBar("[::b]:[::-]", "connect", func(key tcell.Key) {
		command := strings.TrimSpace(app.cmdBar.GetText())
		app.hideCmdBar()
		if key != tcell.KeyEnter || command == "" {
			return
		}
		switch command {
		case "connect":
			app.showConnections()
		default:
			app.setFooter(fmt.Sprintf("[#f44747]Unknown command: %s[-]  [#6a6a6a](available: connect)[-]", tview.Escape(command)))
		}
	})
}

// toggleAuditMode disables audit if currently on, or prompts for the log
// directory then enables it. The prompt pre-fills app.resolvedAuditDir() so
// the user can accept the default with a single Enter, or type a new path.
func (app *App) toggleAuditMode() {
	if app.auditMode && len(app.pending) > 0 {
		app.setFooter("[#dcdcaa]Finish the open transaction first (COMMIT or ROLLBACK): its changes are not in the restore file yet[-]")
		return
	}
	if app.auditMode {
		app.finishAudit()
		app.setConnPanel()
		app.setFooter("[#6a6a6a]Audit logging disabled[-]")
		return
	}

	// Prompt the user to confirm or edit the log directory before enabling.
	app.showCmdBar(
		"[#ffc300]Audit log dir[-]",
		"path…",
		func(key tcell.Key) {
			dir := strings.TrimSpace(app.cmdBar.GetText())
			app.hideCmdBar()
			if key != tcell.KeyEnter {
				return // Esc or Tab → cancelled
			}
			if dir != "" {
				app.auditDir = dir
			}
			_ = app.startAudit() // the footer shows the error
		},
	)
	app.cmdBar.SetText(app.resolvedAuditDir())
}

// resolvedAuditDir returns app.auditDir if set, otherwise the compiled-in
// default (~/.pgview/sessions/).
func (app *App) resolvedAuditDir() string {
	if app.auditDir != "" {
		return app.auditDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".pgview", "sessions")
}

// startAudit creates the audit and restore loggers using app.auditDir (or the
// default if empty) and enables audit mode.
func (app *App) startAudit() error {
	al, err := audit.NewLogger(app.dbName, app.dbUser, app.dbHost, app.version, app.auditDir)
	if err != nil {
		app.setFooter("[#f44747]Audit is OFF, audit log error: " + tview.Escape(err.Error()) + "[-]")
		return err
	}
	server := app.client.Server()
	rl, err := audit.NewRestoreLogger(audit.Target{
		Host: server.Host, Port: server.Port, User: server.User, DBName: server.DBName, SSLMode: server.SSLMode,
	}, al.SessionID(), app.auditDir)
	if err != nil {
		al.Close("")
		app.setFooter("[#f44747]Audit is OFF, restore log error: " + tview.Escape(err.Error()) + "[-]")
		return err
	}
	app.auditLogger = al
	app.restoreLogger = rl
	app.auditMode = true
	app.setConnPanel()
	app.setFooter("[#ffc300]● Audit ON  — " + tview.Escape(al.Path()) + "[-]")
	return nil
}

// finishAudit closes the current audit session, if any, and keeps its summary
// for printing on exit.
func (app *App) finishAudit() {
	if app.auditLogger == nil {
		return
	}
	s := auditSummary{auditPath: app.auditLogger.Path(), dmlCount: app.auditLogger.DMLCount()}
	if app.restoreLogger != nil {
		app.restoreLogger.Close()
		s.restorePath = app.restoreLogger.Path()
		s.undoCommand = app.restoreLogger.UndoCommand()
	}
	app.auditLogger.Close(s.restorePath)
	app.auditSummaries = append(app.auditSummaries, s)
	app.auditLogger, app.restoreLogger = nil, nil
	app.auditMode = false
}

// auditBadge returns the tview-markup badge string when audit mode is active, else "".
// Amber while no DML has been executed; red once ≥1 DML statement is logged.
func (app *App) auditBadge() string {
	if !app.auditMode {
		return ""
	}
	color := "#ffc300" // amber — no DML yet
	if app.auditLogger != nil && app.auditLogger.DMLCount() > 0 {
		color = "#f44747" // red — DML executed this session
	}
	return fmt.Sprintf(" [%s::b]● AUDIT[-::-]", color)
}

// transactionBadge returns the badge for an open or failed transaction, else "".
func (app *App) transactionBadge() string {
	switch {
	case app.client == nil || !app.client.InTransaction():
		return ""
	case app.client.TransactionFailed():
		return " [#f44747::b]● TX FAILED[-::-]"
	}
	return " [#ffc300::b]● TX OPEN[-::-]"
}

// logAudit records r in the audit log when audit mode is active. It is a no-op
// when audit mode is off. The badge changes when the operation ends.
func (app *App) logAudit(r audit.Record) {
	logger := app.auditLogger
	if !app.auditMode || logger == nil {
		return
	}
	logger.Log(r)
}

// setLastDML persists a formatted DML summary in the lastDMLBar.
// kind is "UPDATE", "DELETE", "INSERT", or "TRUNCATE".
// tag is the PostgreSQL command tag returned by the driver (e.g. "UPDATE 1").
// execErr is non-nil when the statement failed.
func (app *App) setLastDML(kind, sql, tag string, execErr error) {
	if kind == "" {
		return
	}

	var kindColor string
	switch kind {
	case "INSERT":
		kindColor = "#00a080" // teal
	case "DELETE", kindTruncate:
		kindColor = "#dc3c3c" // red
	default: // UPDATE
		kindColor = "#be6432" // orange
	}

	// Parse affected row count from the command tag ("UPDATE 3", "INSERT 0 1", etc.).
	rows := int64(-1)
	if execErr == nil && tag != "" {
		if parts := strings.Fields(tag); len(parts) > 0 {
			if n, err := strconv.ParseInt(parts[len(parts)-1], 10, 64); err == nil {
				rows = n
			}
		}
	}

	var statusText string
	switch {
	case execErr != nil:
		statusText = "[#dc3c3c]error[-]"
	case rows < 0:
		statusText = "[#6a6a6a]? rows[-]"
	case rows == 0:
		statusText = "[#dcdcaa]0 rows[-]"
	case rows == 1:
		statusText = "[#00a080]1 row[-]"
	default:
		statusText = fmt.Sprintf("[#00a080]%d rows[-]", rows)
	}

	// Abbreviate SQL: strip leading keyword, flatten whitespace, truncate.
	abbrev := strings.TrimSpace(sql)
	if upper := strings.ToUpper(abbrev); strings.HasPrefix(upper, kind) {
		abbrev = strings.TrimSpace(abbrev[len(kind):])
	}
	abbrev = sqlPreview(abbrev, 72)

	ts := time.Now().Format("15:04:05")
	app.lastDMLBar.SetText(fmt.Sprintf(
		"  [%s::b]● %s[-]  [#6a6a6a]%s[-]  [#888888]·[-]  %s  [#888888]·[-]  [#6a6a6a]%s[-]",
		kindColor, kind,
		tview.Escape(abbrev),
		statusText,
		ts,
	))
}
