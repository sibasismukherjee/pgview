package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/config"
	"github.com/sibasismukherjee/pgview/internal/db"
)

const (
	pageConnections    = "connections"
	pageConnectionForm = "connectionform"

	connectTimeout = 15 * time.Second
)

// connectionPicker lists the saved connections and connects to the chosen one.
type connectionPicker struct {
	app    *App
	path   string // connections.json
	conns  []config.Connection
	table  *tview.Table
	status *tview.TextView
	cancel context.CancelFunc // non-nil while a connection attempt is running
	failed bool               // the status shows why an attempt failed
	leave  func()             // restores the header and footer of the page below
}

// showConnections opens the picker: at startup when no connection was given on
// the command line, and in a session with Ctrl+N or ":connect".
func (app *App) showConnections() {
	app.leaveTransaction("switch connection", func(yes bool) {
		if yes {
			app.openPicker()
		}
	})
}

func (app *App) openPicker() {
	p := &connectionPicker{app: app, leave: app.saveChrome()}

	p.table = tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false).
		SetFixed(1, 0)
	p.table.SetBackgroundColor(tcell.ColorDefault)
	p.table.SetSelectedStyle(tcell.StyleDefault.Reverse(true))
	p.table.SetInputCapture(p.keys)

	p.status = tview.NewTextView().SetDynamicColors(true).SetWordWrap(true)
	p.status.SetBackgroundColor(tcell.ColorDefault)

	layout := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(p.table, 0, 1, true).
		AddItem(p.status, 4, 0, false)
	app.pages.AddPage(pageConnections, layout, true, true)

	path, err := config.ConnectionsPath()
	if err != nil {
		p.fail(err)
	} else {
		p.path = path
		p.reload("")
	}
	p.focus()
}

// saveChrome returns a function that puts the current header, hotkeys, and
// footer back.
func (app *App) saveChrome() func() {
	line1 := app.infoLine1
	info, hints, footer := app.infoBar.GetText(false), app.hintBar.GetText(false), app.footer.GetText(false)
	return func() {
		app.infoLine1 = line1
		app.infoBar.SetText(info)
		app.hintBar.SetText(hints)
		app.footer.SetText(footer)
	}
}

// focus shows the picker's own header and hotkeys and focuses the list.
func (p *connectionPicker) focus() {
	p.app.setHeader("Connections", "")
	if p.app.client == nil {
		p.app.setTooltip(hotkeysConnections + "quit")
	} else {
		p.app.setTooltip(hotkeysConnections + "back")
	}
	p.app.setFooter("")
	p.app.tv.SetFocus(p.app.pages)
}

func (p *connectionPicker) fail(err error) {
	p.status.SetText(" [#f44747]" + tview.Escape(err.Error()) + "[-]")
}

func (p *connectionPicker) info(msg string) {
	p.failed = false
	p.status.SetText(" [#6a6a6a]" + tview.Escape(msg) + "[-]")
}

// reload re-reads the saved connections and selects the one called name, or
// the first when there is none.
func (p *connectionPicker) reload(name string) {
	p.table.Clear()
	p.info("")
	var err error
	if p.conns, err = config.LoadConnections(p.path); err != nil {
		p.fail(err)
		return
	}
	if len(p.conns) == 0 {
		p.table.SetCell(0, 0, tview.NewTableCell(" (no saved connections — press a to add one)").
			SetTextColor(colMuted).
			SetSelectable(false))
		return
	}
	for col, label := range []string{"Name", "Host", "Port", "Database", "User", "SSL mode", "Timeout"} {
		p.table.SetCell(0, col, tview.NewTableCell(fmt.Sprintf(" [::b]%s[::-]", label)).
			SetTextColor(colColHeaderFg).
			SetBackgroundColor(tcell.ColorDefault).
			SetSelectable(false).
			SetExpansion(1))
	}
	selected := 1
	for i, c := range p.conns {
		if c.Name == name {
			selected = i + 1
		}
		timeout := c.QueryTimeout
		if timeout == "" {
			timeout = "default"
		}
		for col, text := range []string{c.Name, c.Host, strconv.Itoa(c.Port), c.DBName, c.User, c.SSLMode, timeout} {
			p.table.SetCell(i+1, col, dataCell(" "+tview.Escape(text)))
		}
	}
	p.table.Select(selected, 0)
}

func (p *connectionPicker) selected() (config.Connection, bool) {
	row, _ := p.table.GetSelection()
	if row < 1 || row > len(p.conns) {
		return config.Connection{}, false
	}
	return p.conns[row-1], true
}

func (p *connectionPicker) keys(event *tcell.EventKey) *tcell.EventKey {
	if p.cancel != nil { // connecting: only Esc does anything
		if event.Key() == tcell.KeyEscape {
			p.cancel()
		}
		return nil
	}
	c, ok := p.selected()
	switch {
	case event.Key() == tcell.KeyEscape && p.failed && p.app.client == nil:
		p.info("") // a reaction to the message, and not meant to quit
		return nil
	case event.Key() == tcell.KeyEscape:
		p.close()
		return nil
	case event.Key() == tcell.KeyEnter:
		if ok {
			p.askPassword(c)
		}
		return nil
	case typed(event) == '?':
		p.app.showHelp()
		return nil
	case typed(event) == 'a':
		p.showForm("Add connection", config.Connection{
			Port: config.DefaultPort, DBName: config.DefaultDBName, SSLMode: config.DefaultSSLMode,
		}, func(edited config.Connection) error {
			return config.AddConnection(p.path, edited)
		})
		return nil
	case typed(event) == 'e':
		if ok {
			p.showForm("Edit connection", c, func(edited config.Connection) error {
				return config.UpdateConnection(p.path, c.Name, edited)
			})
		}
		return nil
	case typed(event) == 'd':
		if ok {
			p.confirmDelete(c)
		}
		return nil
	}
	return event
}

// close returns to the page below, or quits when there is no connection yet.
func (p *connectionPicker) close() {
	if p.app.client == nil {
		p.app.tv.Stop()
		return
	}
	p.app.pages.RemovePage(pageConnections)
	p.leave()
	p.app.tv.SetFocus(p.app.pages)
}

// ── Connecting ───────────────────────────────────────────────────────────────

func (p *connectionPicker) askPassword(c config.Connection) {
	p.info("")
	label := "[::b]password for " + tview.Escape(c.User+"@"+c.Host) + "[::-]"
	p.app.showCmdBar(label, "leave empty if none is needed", func(key tcell.Key) {
		password := p.app.cmdBar.GetText()
		p.app.hideCmdBar()
		if key == tcell.KeyEnter {
			p.connect(c, password)
		}
	})
	p.app.cmdBar.SetMaskCharacter('*')
}

// connect dials in the background so that the UI stays responsive and Esc can
// cancel. The current connection stays active until the new one is ready.
func (p *connectionPicker) connect(c config.Connection, password string) {
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	p.cancel = cancel
	timeout := p.app.cfg.queryTimeoutFor(c)
	p.info(fmt.Sprintf("Connecting to %s… (Esc to cancel)", c.Name))

	go func() {
		client, err := db.ConnectContext(ctx, c.URL(), c.User, password, c.DBName, c.SSLMode)
		var dbName, dbUser string
		if err == nil {
			client.SetQueryTimeout(timeout)
			dbName, dbUser = client.CurrentDB(), client.CurrentUser()
		}
		p.app.tv.QueueUpdateDraw(func() {
			ctxErr := ctx.Err()
			cancel()
			p.cancel = nil
			switch {
			case errors.Is(ctxErr, context.Canceled):
				if client != nil {
					go client.Close()
				}
				p.info("Connection attempt cancelled")
			case err != nil:
				if errors.Is(ctxErr, context.DeadlineExceeded) {
					err = fmt.Errorf("no response from %s within %s", c.Host, connectTimeout)
				}
				p.fail(err)
				p.failed = true
			default:
				p.app.pages.RemovePage(pageConnections)
				p.app.useClient(client, dbName, dbUser)
			}
		})
	}()
}

// ── Editing ──────────────────────────────────────────────────────────────────

func (p *connectionPicker) confirmDelete(c config.Connection) {
	label := fmt.Sprintf("[::b]delete connection %s?[::-]", tview.Escape(strconv.Quote(c.Name)))
	p.app.showCmdBar(label, "type y and press Enter", func(key tcell.Key) {
		answer := strings.TrimSpace(p.app.cmdBar.GetText())
		p.app.hideCmdBar()
		if key != tcell.KeyEnter || !strings.EqualFold(answer, "y") {
			return
		}
		if err := config.DeleteConnection(p.path, c.Name); err != nil {
			p.fail(err)
			return
		}
		p.reload("")
	})
}

// showForm edits c in a form and hands the result to save. The form stays open
// with a message when save returns an error.
func (p *connectionPicker) showForm(title string, c config.Connection, save func(config.Connection) error) {
	app := p.app
	field := func(label, value string) *tview.InputField {
		return tview.NewInputField().SetLabel(label).SetText(value)
	}
	name := field("Name", c.Name)
	host := field("Host", c.Host)
	port := field("Port", strconv.Itoa(c.Port))
	dbname := field("Database", c.DBName)
	user := field("User", c.User)
	sslmode := field("SSL mode", c.SSLMode).SetPlaceholder(strings.Join(config.SSLModes, " | "))
	timeout := field("Query timeout", c.QueryTimeout).SetPlaceholder("default — or a limit like 30s, 5m, 0 = none")

	closeForm := func() {
		app.pages.RemovePage(pageConnectionForm)
		p.focus()
	}
	submit := func() {
		edited := config.Connection{
			Name: name.GetText(), Host: host.GetText(), DBName: dbname.GetText(),
			User: user.GetText(), SSLMode: sslmode.GetText(), QueryTimeout: timeout.GetText(),
		}
		var err error
		if text := strings.TrimSpace(port.GetText()); text != "" {
			if edited.Port, err = strconv.Atoi(text); err != nil {
				err = fmt.Errorf("port %q is not a number", text)
			} else if edited.Port == 0 {
				err = config.ErrPortZero
			}
		}
		if err == nil {
			err = save(edited)
		}
		if err != nil {
			app.setFooter("[#f44747]" + tview.Escape(err.Error()) + "[-]")
			return
		}
		closeForm()
		p.reload(strings.TrimSpace(edited.Name))
	}

	form := tview.NewForm().
		SetItemPadding(0).
		SetLabelColor(colPageTitle).
		SetFieldBackgroundColor(tcell.ColorDefault).
		SetFieldTextColor(tcell.ColorDefault).
		SetButtonStyle(tcell.StyleDefault).
		SetButtonActivatedStyle(tcell.StyleDefault.Reverse(true)).
		SetCancelFunc(closeForm)
	form.SetBackgroundColor(tcell.ColorDefault)
	for _, item := range []*tview.InputField{name, host, port, dbname, user, sslmode, timeout} {
		item.SetPlaceholderStyle(tcell.StyleDefault.Foreground(colMuted))
		form.AddFormItem(item)
	}
	form.AddButton("Save", submit).AddButton("Cancel", closeForm)
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyCtrlS {
			submit()
			return nil
		}
		return event
	})

	app.pages.AddPage(pageConnectionForm, form, true, true)
	app.setHeader(title, "passwords are never saved")
	app.setTooltip(hotkeysConnectionForm)
	app.setFooter("")
	app.tv.SetFocus(form)
}
