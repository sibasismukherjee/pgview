# Changelog

All notable changes to pgview are documented here. For a short summary of each release, see [RELEASE.md](RELEASE.md).

---

## [v0.9.0] — 2027-01-02

### Added

- `?` shows a help screen with the keys of the current view and all others ([#84](https://github.com/sibasismukherjee/pgview/issues/84))
- `[` and `]` switch between the results when several statements ran at once. The last result that has rows is shown first ([#86](https://github.com/sibasismukherjee/pgview/issues/86))
- `x` removes the filter that was added last ([#100](https://github.com/sibasismukherjee/pgview/issues/100))
- Materialized views in the table list, search, and schema browser ([#88](https://github.com/sibasismukherjee/pgview/issues/88))
- `sql_row_limit` in `config.yml`: the SQL editor loads at most 10,000 rows per result by default, and says when there are more ([#101](https://github.com/sibasismukherjee/pgview/issues/101))

### Changed

- The SQL editor keeps text that has not run until it is opened again, and `Ctrl+Z` undoes loading a template, history entry, or bookmark. The row viewer asks before it discards changes ([#85](https://github.com/sibasismukherjee/pgview/issues/85))
- The undo command that pgview prints contains the server, port, and user, stops at the first error, and undoes everything or nothing ([#89](https://github.com/sibasismukherjee/pgview/issues/89))
- The row viewer does not overwrite a field that someone else has changed since the row was loaded ([#90](https://github.com/sibasismukherjee/pgview/issues/90))
- JSON exports contain numbers, booleans, and JSON values as such, and keep the order of the columns. Before, every value was text ([#92](https://github.com/sibasismukherjee/pgview/issues/92))
- Line breaks in values are shown as `↵`. The row viewer shows such a value in full and edits it in a text area ([#91](https://github.com/sibasismukherjee/pgview/issues/91))
- The Columns tab shows full types, such as `text[]` and `character varying(20)` ([#95](https://github.com/sibasismukherjee/pgview/issues/95))
- Going back to the table list selects the table that was open ([#93](https://github.com/sibasismukherjee/pgview/issues/93))
- `n` stops at the last page ([#94](https://github.com/sibasismukherjee/pgview/issues/94))
- `-dml-confirm -1` also asks when saving in the row viewer ([#99](https://github.com/sibasismukherjee/pgview/issues/99))
- With `-audit` or `PGVIEW_AUDIT=1`, pgview does not start when the audit files cannot be created ([#98](https://github.com/sibasismukherjee/pgview/issues/98))
- The header shows user, host, and badges in rows of their own, so that the host is visible in small windows ([#102](https://github.com/sibasismukherjee/pgview/issues/102))

### Fixed

- After a failed connection at startup, the first `Esc` clears the message instead of quitting ([#87](https://github.com/sibasismukherjee/pgview/issues/87))
- A failed connection shows the real reason, and not that the server refused TLS ([#96](https://github.com/sibasismukherjee/pgview/issues/96))
- Every audit session is listed on exit, also after switching audit mode off and on ([#97](https://github.com/sibasismukherjee/pgview/issues/97))
- Saving bookmarks or connections no longer replaces a write-protected file ([#103](https://github.com/sibasismukherjee/pgview/issues/103))
- `-help` shows the default of `-dml-confirm` and mentions `add-connection` ([#104](https://github.com/sibasismukherjee/pgview/issues/104))
- `Esc` in the SQL editor returns to the view where it was opened

---

## [v0.8.0] — 2027-01-02

### Added

- Query plans: `Ctrl+X` in the SQL editor shows the plan without running the query, and `a` runs it with `EXPLAIN (ANALYZE, BUFFERS)`. Scan types are coloured and slow steps are marked. `ANALYZE` is refused for statements that change data ([#12](https://github.com/sibasismukherjee/pgview/issues/12))
- Bookmarks: `Ctrl+S` in the SQL editor saves the query under a name, and `Ctrl+P` searches, loads, and deletes saved queries. They are stored in `~/.pgview/bookmarks.json` ([#15](https://github.com/sibasismukherjee/pgview/issues/15))
- Filter builder: `F` in the data view builds a filter for the current column. Filters are listed above the rows and combined with the `/` filter ([#17](https://github.com/sibasismukherjee/pgview/issues/17))
- Sorting: `s` sorts by the current column, and `S` adds it as a further sort level, up to three. Exports keep the order ([#21](https://github.com/sibasismukherjee/pgview/issues/21))
- `c` in the data view clears all filters and the sort order
- A current column in the data view, highlighted in the header. Choose it with `←` / `→` or a click on the header

### Changed

- `y` in the data view copies the value in the current column. Before, it always copied the first column
- `←` / `→` in the data view move the current column instead of only scrolling
- `Ctrl+X` in the SQL editor no longer cuts the selected text
- The hotkeys in the header of the data view and the SQL editor fit a window of 120 columns
- The demo recording shows the current version, including the connection picker ([#46](https://github.com/sibasismukherjee/pgview/issues/46))
- Queries run in the background. `Esc` or `Ctrl+C` cancels the running query on the server, and other keys do nothing until it has finished ([#64](https://github.com/sibasismukherjee/pgview/issues/64))
- `Ctrl+C` asks before it quits when a transaction is open
- After a write, pgview asks again before the commit when the real number of rows is above the limit ([#65](https://github.com/sibasismukherjee/pgview/issues/65))
- `!=` in the `/` filter and the filter builder includes rows where the column is NULL. Arrays are compared without regard to case in the `/` filter ([#71](https://github.com/sibasismukherjee/pgview/issues/71))
- A filter with an unknown column or an unclear operator gives a message ([#72](https://github.com/sibasismukherjee/pgview/issues/72))
- pgview does not start with an invalid or unknown setting in `config.yml`, and names the line ([#77](https://github.com/sibasismukherjee/pgview/issues/77))
- Tables are always sorted by their primary key last, so that no row repeats or goes missing between pages ([#52](https://github.com/sibasismukherjee/pgview/issues/52))
- `make demo-gif` records the demo in a container, from one file per scene. It replaces `assets/demo.tape` and `assets/demo-seed.sh`

### Fixed

- Closing the row viewer or the SQL editor keeps the table name, filter, and row count in the header and footer

**Data safety**
- The row estimate before a write never executes anything, also with several statements ([#49](https://github.com/sibasismukherjee/pgview/issues/49))
- A transaction opened with `BEGIN` stays open in audit mode and when saving a row. The restore file only contains committed changes ([#50](https://github.com/sibasismukherjee/pgview/issues/50))
- Exporting a SQL result writes the rows on the screen and does not run the statement again. Tables are exported in a read-only transaction ([#51](https://github.com/sibasismukherjee/pgview/issues/51))
- The confirmation recognises writes after comments, in `WITH`, `MERGE`, `DO`, `CALL`, and `EXPLAIN ANALYZE`, and asks when it cannot tell the number of rows ([#55](https://github.com/sibasismukherjee/pgview/issues/55))
- The restore file includes rows that change through foreign keys, and warns about triggers ([#54](https://github.com/sibasismukherjee/pgview/issues/54))
- The text `NULL` is no longer treated as a missing value ([#57](https://github.com/sibasismukherjee/pgview/issues/57))
- pgview asks before an export replaces a file ([#61](https://github.com/sibasismukherjee/pgview/issues/61))
- The header shows an open or failed transaction, and quitting or switching connection asks first ([#62](https://github.com/sibasismukherjee/pgview/issues/62))
- Closing the terminal or ending pgview with a signal finishes the audit files ([#78](https://github.com/sibasismukherjee/pgview/issues/78))

**Connecting**
- The `sslmode` and other parameters of a URL are used, unless a flag says otherwise ([#53](https://github.com/sibasismukherjee/pgview/issues/53))
- pgview only asks for what neither the URL nor the flags contain ([#66](https://github.com/sibasismukherjee/pgview/issues/66))
- Port 0 is refused when saving a connection ([#81](https://github.com/sibasismukherjee/pgview/issues/81))

**Data view and row viewer**
- `f` no longer opens an empty row ([#56](https://github.com/sibasismukherjee/pgview/issues/56))
- Opening a table while its statistics load no longer fails ([#59](https://github.com/sibasismukherjee/pgview/issues/59))
- `r` repeats a SQL query, asking first if it is a write. `n` and `p` leave a SQL result alone ([#63](https://github.com/sibasismukherjee/pgview/issues/63))
- Names, values, and errors that contain square brackets are shown in full ([#68](https://github.com/sibasismukherjee/pgview/issues/68))
- The `/` filter works for all `json` and `jsonb` values ([#69](https://github.com/sibasismukherjee/pgview/issues/69)), treats only `%` as a wildcard ([#70](https://github.com/sibasismukherjee/pgview/issues/70)), and accepts quoted column names ([#72](https://github.com/sibasismukherjee/pgview/issues/72))
- A rejected filter keeps the previous rows and filter ([#73](https://github.com/sibasismukherjee/pgview/issues/73))
- Copying an empty or missing value says so and leaves the clipboard alone ([#76](https://github.com/sibasismukherjee/pgview/issues/76))
- The row viewer shows "SQL result" instead of the last table ([#80](https://github.com/sibasismukherjee/pgview/issues/80))
- Swiping left and right on a touchpad works, through an update of `tcell` to 2.13.10 ([#79](https://github.com/sibasismukherjee/pgview/issues/79))

**SQL editor, search, and schema browser**
- The DDL tab shows SQL that can be run, including identity and generated columns, collations, partitions, and views ([#58](https://github.com/sibasismukherjee/pgview/issues/58))
- Templates use the whole primary key and only leave out columns that the database fills in ([#60](https://github.com/sibasismukherjee/pgview/issues/60))
- Completion suggests operators after a column name, quotes names, and works after `SELECT` ([#67](https://github.com/sibasismukherjee/pgview/issues/67))
- Table search puts the closest name first ([#74](https://github.com/sibasismukherjee/pgview/issues/74)) and shows letters such as `ß` correctly ([#75](https://github.com/sibasismukherjee/pgview/issues/75))

### Removed

- The outdated binary `bin/pgview` from the repository

---

## [v0.7.1] — 2026-12-30

### Security

- Update the PostgreSQL driver `pgx` from 5.5.5 to 5.9.2, which fixes CVE-2026-33815, CVE-2026-33816, and CVE-2026-41889
- Remove the `golang.org/x/crypto` dependency, which had several known vulnerabilities. The new driver does not need it
- Update `golang.org/x/text` to 0.41.0, which fixes GO-2026-6629 and GO-2026-5970. pgview uses it when it connects

### Changed

- Building from source requires Go 1.25 or later

---

## [v0.7.0] — 2026-12-30

### Added

**Connection manager** (closes [#9](https://github.com/sibasismukherjee/pgview/issues/9))
- Connection picker at startup when no connection flags are given: `Enter` connects, `a` / `e` / `d` add, edit, and delete, `Esc` quits
- `Ctrl+N` or `:connect` opens the picker during a session. The current connection stays open until the new one succeeds
- `pgview add-connection --name … --host … --user …` saves a connection from a script
- Connections are stored in `~/.pgview/connections.json`. Passwords are never saved; pgview asks on each connect
- With audit logging on, switching connection finishes the audit session and starts a new one, so a restore file only ever covers one database

**Query timeout** (closes [#36](https://github.com/sibasismukherjee/pgview/issues/36))
- Every query, read or write, is stopped after 60 seconds by default. The query is cancelled on the server and the connection stays usable
- Works behind pgBouncer in transaction mode, where `SET statement_timeout` does not stick between statements
- Configurable with `-query-timeout`, per saved connection, or with `query_timeout` in `config.yml`; `0` disables it
- An export that times out is retried once

**Demo kit**
- `demo/start.sh` starts a local PostgreSQL with sample data and opens it in pgview

### Changed

- Queries that take longer than 60 seconds used to run to the end and are now stopped. Set `query_timeout` to allow more time
- With audit logging on, an `UPDATE` or `DELETE` is reported as not run when reading the original rows for the restore file fails. Before, the error only said that the transaction was aborted
- `pgview` without connection flags opens the picker instead of prompting for host, username, database, and password. The prompts remain when only some connection flags are given or when input is piped

### Fixed

- Values of every type are shown and exported as PostgreSQL formats them ([#41](https://github.com/sibasismukherjee/pgview/issues/41)):
  - `numeric`, JSON, `time`, `interval`, range, and geometric values were shown in Go's internal format, such as `{150 -2 false finite true}` for `1.50`
  - Timestamps and dates look as in `psql`: `2026-01-02 03:04:05+00`, `2026-01-02`
  - The DML confirmation follows `dml_confirm_threshold` again. Before, the row estimate could not be read, so every write in the SQL editor asked for confirmation
- Row editor ([#39](https://github.com/sibasismukherjee/pgview/issues/39)):
  - Saving a row uses the whole primary key. Before, only its first column was used, so other rows with the same value were changed too
  - A row of a table without a primary key can no longer be edited. Before, its first column was used to find the row
  - A save that does not change exactly one row is rolled back and reported
  - SQL editor results are read-only in the row viewer. Before, a save changed the table opened last
- Audit restore file ([#37](https://github.com/sibasismukherjee/pgview/issues/37)):
  - Restore statements and the audit log use the table named in the SQL. Before, they used the table opened last, so the restore file could change the wrong table or stay empty
  - An `INSERT` of several rows is fully undone. Before, only the first row was removed
  - Rows are found by all columns of a composite primary key, and a `WHERE` in a subquery, `UPDATE … FROM`, `DELETE … USING`, and `RETURNING` are handled
  - Values of every data type are restored unchanged, including JSON, arrays, and text with line breaks
  - An `UPDATE` only restores the columns it changed
  - A change that cannot be undone, such as `TRUNCATE` or DDL, is recorded with the reason in the restore file and shown in the footer
  - The undo command names one file, and uses `tail -r` on macOS, which has no `tac`
- pgview builds and its tests pass on Windows, for development only. Released platforms are unchanged

---

## [v0.6.0] — 2026-03-31

### Changed

- README fully redesigned: scenario-first narrative (incident response, schema exploration, safe data fixup, data export), concise feature table, portfolio site link for full docs; keyboard reference and detailed usage moved to the portfolio docs page
- Demo tape updated to show SQL result bar, clipboard copy (`y`), and a narrative flow around a real investigation workflow
- Docs site blockquote moved above the demo GIF so it is visible before any prose
- Install one-liner now fetches the latest release tag dynamically (`-sfL`, correct artifact naming `pgview_${TAG}_${OS}_${ARCH}`)
- WSL2 note added to Install section
- Interactive prompt flow described under Connect section

---

## [v0.5.1] — 2026-03-31

### Added

**SQL result bar**
- After running a query in the SQL editor, the executed SQL statement is displayed in a compact panel above the data grid (dim `▸` leader, colour-highlighted SQL text)
- Multi-line queries show the first line with the `▸` marker; subsequent lines are indented; the bar height is capped at 5 rows
- The bar is hidden during normal table browse (`Enter` from the table list) and only appears for SQL editor results

**Clipboard copy** (closes [#14](https://github.com/sibasismukherjee/pgview/issues/14))
- `y` in the data grid copies the focused cell value to the clipboard; NULL copies as an empty string
- `y` in the row viewer copies the selected field value to the clipboard
- Status bar shows `Copied: <preview>` (truncated at 40 chars) on success, or an error in red if no clipboard tool is available
- macOS: uses `pbcopy`; Linux: tries `wl-copy`, `xclip`, `xsel` in order; inside tmux (`$TMUX` set): uses `tmux set-buffer` regardless of OS — no external Go dependencies added

### Fixed

- Single-element PostgreSQL arrays (e.g. `text[]` with one element) no longer display as blank in the data grid. `pgx` returns arrays as `[]any`; the previous `fmt.Sprintf("%v", ...)` produced `[elem]` which tview silently consumed as a colour tag. Values now render as `{elem}` PostgreSQL notation.
- Export (`E`) no longer freezes the TUI when a filter is active or when the table is large. The re-query now runs in a background goroutine with `QueueUpdateDraw` for footer updates.

---

## [v0.5.0] — 2026-03-30

### Added

**NULL vs empty string visual distinction** (closes [#18](https://github.com/sibasismukherjee/pgview/issues/18))
- NULL cells now render as `∅` in muted/dim style across all views (data browse, SQL results, row viewer)
- Empty string cells render as `''` in the same muted style — visually distinct from both NULL and non-empty values
- Row viewer reflects this consistently: unmodified fields show `∅`/`''` via `typedCell`; modified fields display `∅` or `''` in the `(edited)` marker rather than a blank
- Raw DB values stored as cell references (`SetReference`) so the row editor always sees `"NULL"` vs `""` regardless of the rendered glyph — editing, save logic, and restore SQL are unaffected

**Audit logging**
- `Ctrl+A` toggles audit mode; a `● AUDIT` badge appears in the header (amber while no DML has run, red after the first DML)
- Every statement (SELECT, DML, filter, stats) is written to a plain-text audit log in `~/.pgview/sessions/` (configurable)
- A companion restore SQL file is written alongside the audit log with the inverse DML (UPDATEs become the original values, DELETEs become INSERTs, INSERTs become DELETE keyed on the RETURNING PK) so the session can be rolled back with `tac <restore file> | grep -v '^--' | psql`
- DML confirmation prompt fires before any `UPDATE`, `DELETE`, or `TRUNCATE` that would affect more than the configured threshold (default 50 rows); the threshold is checked via `COUNT(*)` using the same WHERE clause
- `-audit` flag and `PGVIEW_AUDIT=1` env var pre-enable audit mode at startup
- Ctrl+A prompts for the log directory (pre-filled with the resolved default) before enabling; accepts `Enter` to confirm or `Esc` to cancel

**Configurable audit directory**
- Log directory resolved with priority: `config.yml` `audit_dir:` key < `PGVIEW_AUDIT_DIR` env < `-audit-dir` CLI flag
- `~` is expanded in `config.yml`; inline YAML comments are stripped
- `~/.pgview/config.yml` also controls `dml_confirm_threshold` (0 = disable, -1 = always confirm, >0 = threshold)

**Audit exit summary**
- On quit, pgview prints a formatted ANSI banner to stdout with the audit log path, restore SQL path, row count of DML statements, and the `tac … | psql` undo command

**Persistent DML history bar**
- A dedicated strip above the footer always shows the last executed DML statement: type (INSERT / UPDATE / DELETE / TRUNCATE) colour-coded, abbreviated SQL, affected row count, and a timestamp
- Visible across all views; survives page navigation

**Dynamic table stats**
- Table stats (estimated row count, PK, index count) now appear automatically in the info bar as the cursor scrolls through the table list — no `i` key needed
- Stats are fetched in a background goroutine; the info bar updates only if the cursor is still on the same table when the result arrives, preventing stale updates on fast scrolling

**pg/view header logo**
- The top-left connection panel now shows a compact box-drawing `pg view` logo (`┌─╮╭─╮ / ├─╯│ ╰╮ view / ╵  └──╯`) with blue strokes for "p" and teal for "g"
- Header layout changed: logo panel is fixed 32 chars; hint bar is flex (×3); info bar is flex (×2) — the Ctrl+A audit hotkey is no longer hidden on typical terminal widths

### Fixed

- `UPDATE` statement built by the row editor no longer uses tview markup-contaminated column names (e.g. `"[::b]id[::-]"`) — column names are read from `app.tableColumns`, not from rendered cell text
- Restore pre-capture (`buildPreCaptureSelect`) now correctly detects `WHERE` clauses in multi-line SQL editor queries (fixes `\n WHERE` being missed by `strings.LastIndex`)

### Changed

- `i` key removed from table list and data view; table stats are shown automatically via scroll (see above)
- Table list hotkeys split into two rows so all bindings (including `Ctrl+A`) fit on typical terminal widths
- `i` key in table list no longer mutates `app.curTable`

---

## [v0.4.1] — 2026-03-27

### Added

**Fuzzy table search**
- Press `/` in the table list to open a full-screen fuzzy finder across all schemas and tables
- Results update immediately as you type; matched characters are highlighted in blue; schema names shown muted, table names in white
- Fuzzy scoring rewards consecutive character runs and word-boundary matches so `ord` ranks `orders` above `order_audit_log` even if both match
- `↑`/`↓` navigate the result list; `Enter` opens the selected table's data view; `Esc` returns to the table list with no change
- Replaces the previous simple substring filter on `/` in the table list

**Export to CSV / JSON**
- Press `E` (Shift+E) in the data view to start an interactive export flow (works for both table browse and SQL result views)
- Two-step prompt: first choose format (`csv` or `json`), then confirm or edit the file path (pre-filled with `~/export_<table>_<timestamp>.<ext>`)
- Export re-runs the current query without `LIMIT`/`OFFSET` — all rows are written, not just the visible page
- CSV: header row + data rows; NULL → empty string
- JSON: array of objects; NULL → `null`
- Confirmation shown in the footer on success; error shown if the file is not writable
- New package `internal/export/` with `WriteCSV` and `WriteJSON` functions

**Schema browser (4-tab panel)**
- Press `d` from the table list or data view to open the schema browser — replaces the single-column describe view with a full 4-tab panel
- **Columns tab** (`1`) — column name, type, nullability, and default; same data as the old describe view
- **Indexes tab** (`2`) — index name, unique flag, primary flag, access method (btree/gin/…), and the full `pg_get_indexdef` definition
- **Constraints tab** (`3`) — constraint name, type (PRIMARY KEY / FOREIGN KEY / UNIQUE / CHECK) with colour coding, and the `pg_get_constraintdef` definition
- **DDL tab** (`4`) — a reconstructed `CREATE TABLE` statement with column definitions (accurate types via `pg_catalog.format_type`), inline constraints, and standalone `CREATE INDEX` statements for non-primary indexes
- Navigate tabs with `1`–`4` number keys or `Tab` / `Shift+Tab` to cycle
- `Enter` on any row-selection tab navigates to the data view; `Esc` returns to the table list; `e` opens the SQL editor
- Mouse scroll works on Columns, Indexes, and Constraints tabs (row-selection tables); DDL tab scrolls as plain text
- Three new DB queries added to `internal/db/schema.go`: `SchemaIndexes`, `SchemaConstraints`, `SchemaDDLCols`

---

## [v0.4.0] — 2026-03-27

### Added

**SQL templates panel**
- `Ctrl+T` in the SQL editor opens a templates panel on the left side (top 2/3 of the left column, above history)
- Templates are pre-filled with the current table's real column names, quoted identifiers, and primary-key column
- Categories: **Query** (SELECT \*, SELECT cols, SELECT WHERE, COUNT), **Write** (INSERT, UPDATE, DELETE, UPSERT with ON CONFLICT), **DDL** (ADD COLUMN, DROP COLUMN, CREATE INDEX, ANALYZE, TRUNCATE)
- Category headers are non-selectable; use `↑`/`↓` to navigate, `Enter` to load into editor, `Esc` to return focus to editor
- When opened from the table list (no `curTable`), generic `schema`/`table`/`col1` placeholders are used

**Mouse and touchpad scroll**
- Vertical scroll (mouse wheel or two-finger swipe) moves the row selection in all table views (table list, data view, describe view); works with any number of rows including when all rows fit on screen
- Horizontal scroll (two-finger horizontal swipe on touchpad, `WheelLeft`/`WheelRight`) pans the column viewport in wide result sets — no arrow keys required
- SQL editor's TextArea handles its own scroll natively and is unaffected

**Row viewer and inline editor**
- `f` in the data view now opens a full-screen Row Viewer instead of the previous single-cell text popup
- All columns of the selected row are shown in a two-column bordered table: **Column | Value**, with type-aware colouring (numbers, booleans, UUIDs, timestamps, JSON, NULL) matching the data view
- **Edit mode**: press `e` or `Enter` on any field to open the input bar pre-filled with the current value; confirm with `Enter` or cancel with `Esc`
- Modified fields are highlighted in teal with an `(edited)` marker; the footer shows the count of unsaved changes
- **Save**: `Ctrl+S` builds `UPDATE schema.table SET col = 'val' WHERE pk = 'orig_val'` and executes it; the original PK value is used in `WHERE` so edits to the PK itself route to the correct row; the data view refreshes on success
- `NULL` (any case) is written as `col = NULL` rather than a quoted string
- `pgQuoteLiteral()` added for safe single-quote escaping of all user-supplied values
- Hotkey hint on the data view updated from "full cell" to "row view/edit"

### Fixed

- Hotkey tooltip bar now correctly restores the previous view's hotkeys when exiting the SQL editor via `Esc` — previously the tooltip stayed on the SQL editor hotkeys after returning to the table list or data view

---

## [v0.3.0] — 2026-03-27

### Added

**Smart filter DSL for the data view**
- Press `/` in the data view to open a filter prompt with a mini-language:
  - `col=val` — exact match; `col=%val%` — substring; `col!=val` — negation
  - `col>val`, `col>=val`, `col<val`, `col<=val` — numeric/date comparisons
  - `name="john doe"` — quote values that contain spaces
  - `freetext` — searches across all columns with `ILIKE '%freetext%'`
  - Multiple terms are whitespace-separated and AND-ed together
- Array columns (`text[]`, `int[]`, `uuid[]`, etc.) match element-wise:
  - `tags=eg` generates `'eg' = ANY(tags)` instead of casting the whole array to text
  - `tags=%eg%` generates `EXISTS (SELECT 1 FROM unnest(tags) _t WHERE _t::text ILIKE '%eg%')`
- JSONB columns match element-wise via `@> jsonb_build_array(val::text)` (exact) and `EXISTS + jsonb_array_elements_text` (wildcard)
- The active WHERE clause is shown in the footer while a filter is applied
- Column OIDs are captured from `pgx` field descriptors after each query and used for type dispatch

**Schema-aware SQL completion**
- `Tab` in the SQL editor now uses clause context (SELECT, WHERE, FROM, JOIN, ORDER BY, …) to prioritise suggestions:
  1. Type-matched operator when the previous token is a known column in WHERE/ON/HAVING
  2. Table name in FROM/JOIN context
  3. Column name in SELECT/WHERE/ORDER BY/etc. context
  4. SQL keyword or table name fallback
- Operator suggestions are type-aware: `LIKE`/`ILIKE` for text, `>=`/`<=` for timestamps and dates, `IS TRUE`/`IS FALSE` for booleans, `->`/`->>` for JSON, `= ANY(` for arrays, `@>`/`?` for JSONB
- Column schema is fetched lazily via `DescribeTable` and cached per table per editor session

**k9s-style 3-column header bar**
- Header is now a 3-column flex bar (equal width) replacing the previous stacked layout:
  - **Left** — connection panel: app name + `user@db · host`
  - **Middle** — context-sensitive hotkey hints
  - **Right** — page title + table name; row count and stats on row 2
- Each column has a visually distinct background (sidebar gray / editor dark / deep navy)

**SQL history panel**
- `Ctrl+R` in the SQL editor opens a navigable history panel (up to 50 queries, most-recent-first)
- Press `Enter` to load a history entry back into the editor; `Esc` to return

**Full cell viewer**
- Press `f` in the data view to open a popup showing the full raw content of the selected cell
- Useful for inspecting long JSON payloads, UUIDs, and truncated strings

**Table metadata stats**
- Press `i` in the table list or data view to show estimated row count, primary key columns, and index count in the info bar
- Stats come from `pg_class` and `information_schema` without a full table scan

**Connection info panel**
- Top-left header column always shows the connected `user@db · host`

### Fixed

- `col=val` filter no longer falls back to free-text search when `app.tableColumns` is not yet populated
- Filter returning 0 rows no longer locks the keyboard — `Esc` and `r` now work correctly (focus is explicitly returned to the data widget after the filter prompt closes)
- `i` hotkey in the table list no longer mutates `app.curTable`
- Hotkey bar layout no longer wraps or floats on narrow terminals
- PgBouncer compatibility: simple query protocol is used unconditionally; extended protocol probe removed

### Changed

- `=` and `!=` operators no longer auto-wrap values in `%` wildcards — type `col=%val%` explicitly for substring matching
- Column type info (`DataType`, `UdtName`, `OID`) is now stored in `columnInfo` and populated after every data query

---

## [v0.2.1] — 2026-03-26

### Fixed

- Prompt for database name when no `-dbname` flag is provided
- Reliable cursor offset in SQL completion popup; show popup on empty prefix

---

## [v0.2.0] — 2026-03-26

### Added

- Full-screen TUI rewrite using `tview` and `tcell`
- Table list, data view, describe view, and SQL editor
- Paginated data view (`n`/`p`, 200 rows per page)
- Tab completion for SQL keywords and table names
- Type-aware cell colouring (numbers, booleans, UUIDs, timestamps, JSON, NULL)
- Secure password prompt (no echo)

---

[v0.9.0]: https://github.com/sibasismukherjee/pgview/compare/v0.8.0...v0.9.0
[v0.8.0]: https://github.com/sibasismukherjee/pgview/compare/v0.7.1...v0.8.0
[v0.7.1]: https://github.com/sibasismukherjee/pgview/compare/v0.7.0...v0.7.1
[v0.7.0]: https://github.com/sibasismukherjee/pgview/compare/v0.6.0...v0.7.0
[v0.6.0]: https://github.com/sibasismukherjee/pgview/compare/v0.5.1...v0.6.0
[v0.5.1]: https://github.com/sibasismukherjee/pgview/compare/v0.5.0...v0.5.1
[v0.5.0]: https://github.com/sibasismukherjee/pgview/compare/v0.4.1...v0.5.0
[v0.4.1]: https://github.com/sibasismukherjee/pgview/compare/v0.4.0...v0.4.1
[v0.4.0]: https://github.com/sibasismukherjee/pgview/compare/v0.3.0...v0.4.0
[v0.3.0]: https://github.com/sibasismukherjee/pgview/compare/v0.2.1...v0.3.0
[v0.2.1]: https://github.com/sibasismukherjee/pgview/compare/v0.2.0...v0.2.1
[v0.2.0]: https://github.com/sibasismukherjee/pgview/releases/tag/v0.2.0
