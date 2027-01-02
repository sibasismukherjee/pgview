# Releases

A summary of every pgview release, newest first: what changed, what to watch out
for when upgrading, and what was published. For the full list of changes, see
[CHANGELOG.md](CHANGELOG.md). Binaries are on the
[GitHub releases page](https://github.com/sibasismukherjee/pgview/releases).

pgview uses [semantic versioning](https://semver.org/). Before 1.0.0, minor
releases may change key bindings and defaults. Such changes are listed under
**Upgrade notes**.

| Version | Date | Type | Highlights |
|---------|------|------|------------|
| [v0.9.0](#v090) | 2027-01-02 | Minor | Help screen, several results, safer edits and undo, 21 usability improvements |
| [v0.8.0](#v080) | 2027-01-02 | Minor | Query plans, bookmarks, filter builder, sorting, 33 bug fixes |
| [v0.7.1](#v071) | 2026-12-30 | Patch | Security updates of dependencies |
| [v0.7.0](#v070) | 2026-12-30 | Minor | Connection manager, query timeout, fixes for wrong-row edits and value formats |
| [v0.6.0](#v060) | 2026-03-31 | Minor | README redesign, simpler install |
| [v0.5.1](#v051) | 2026-03-31 | Patch | SQL result bar, clipboard copy, export and array fixes |
| [v0.5.0](#v050) | 2026-03-30 | Minor | Audit logging with restore SQL, DML confirmation, NULL display |
| [v0.4.1](#v041) | 2026-03-27 | Patch | Fuzzy table search, CSV/JSON export, schema browser |
| [v0.4.0](#v040) | 2026-03-27 | Minor | Row viewer and editor, SQL templates, mouse scroll |
| [v0.3.0](#v030) | 2026-03-27 | Minor | Filter DSL, schema-aware completion, query history |
| [v0.2.1](#v021) | 2026-03-26 | Patch | Tab completion and startup prompt fixes |
| [v0.2.0](#v020) | 2026-03-26 | Minor | First release: full-screen TUI |

---

## v0.9.0

**2027-01-02** · 21 improvements that make pgview easier to use and harder to lose work with.

**Highlights**
- **Help:** `?` lists the keys of every view ([#84](https://github.com/sibasismukherjee/pgview/issues/84))
- **Nothing gets lost:** the SQL editor keeps text that has not run, and the row viewer asks before it discards changes or overwrites those of someone else ([#85](https://github.com/sibasismukherjee/pgview/issues/85), [#90](https://github.com/sibasismukherjee/pgview/issues/90))
- **Several statements:** `[` and `]` switch between their results ([#86](https://github.com/sibasismukherjee/pgview/issues/86))
- **Safer undo:** the printed undo command names the server and undoes everything or nothing ([#89](https://github.com/sibasismukherjee/pgview/issues/89))
- **Materialized views** in the table list and the schema browser ([#88](https://github.com/sibasismukherjee/pgview/issues/88))

See the [changelog](CHANGELOG.md) for all changes.

**Upgrade notes**
- JSON exports now contain numbers, booleans, and nested JSON instead of text. Check scripts that read them
- The SQL editor loads at most 10,000 rows per result. Set `sql_row_limit` in `~/.pgview/config.yml` to change this; `0` loads all
- With `-audit`, pgview does not start when it cannot create the audit files
- `-dml-confirm -1` also asks when you save in the row viewer

- **Binaries:** Linux and macOS, amd64 and arm64
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.9.0) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.8.0...v0.9.0)

---

## v0.8.0

**2027-01-02** · Explain queries, keep the ones you need again, and filter and sort without writing SQL.

**Highlights**
- **Query plans:** `Ctrl+X` in the SQL editor shows the plan, and `a` measures it with `EXPLAIN ANALYZE` and marks slow steps ([#12](https://github.com/sibasismukherjee/pgview/issues/12))
- **Bookmarks:** save a query with `Ctrl+S` and find it again with `Ctrl+P` ([#15](https://github.com/sibasismukherjee/pgview/issues/15))
- **Filter builder:** `F` in the data view builds a filter for the current column ([#17](https://github.com/sibasismukherjee/pgview/issues/17))
- **Sorting:** `s` sorts by the current column, `S` adds more sort levels ([#21](https://github.com/sibasismukherjee/pgview/issues/21))
- **Safer writes:** a write is checked against the row limit again before the commit, and the restore file covers rows changed through foreign keys ([#65](https://github.com/sibasismukherjee/pgview/issues/65), [#54](https://github.com/sibasismukherjee/pgview/issues/54))
- **Cancel a query:** `Esc` stops a running query on the server ([#64](https://github.com/sibasismukherjee/pgview/issues/64))
- **33 bugs fixed**, found in a test of the whole program. See the [changelog](CHANGELOG.md)

**Upgrade notes**
- `!=` in filters now includes rows where the column is NULL
- pgview does not start when `config.yml` has an invalid or unknown setting. The message names the line
- The `sslmode` of a URL now applies. Before, pgview always used `prefer` unless you gave `-sslmode`
- `y` in the data view copies the value in the current column, not always the first one. Choose the column with `←` / `→`
- `Ctrl+X` in the SQL editor shows the query plan and no longer cuts text

- **Binaries:** Linux and macOS, amd64 and arm64
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.8.0) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.7.1...v0.8.0)

---

## v0.7.1

**2026-12-30** · Security updates of dependencies. pgview itself works as before.

**Fixes**
- The PostgreSQL driver and `golang.org/x/text` are updated, and `golang.org/x/crypto` is removed, to fix known vulnerabilities

**Upgrade notes**
- Building from source requires Go 1.25 or later. The binaries are not affected

- **Binaries:** Linux and macOS, amd64 and arm64
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.7.1) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.7.0...v0.7.1)

---

## v0.7.0

**2026-12-30** · Save connections, stop runaway queries by default, and edit rows safely. Upgrading is recommended: earlier versions could change the wrong rows.

**Highlights**
- **Connection manager:** pick a saved connection at startup, or switch during a session with `Ctrl+N` or `:connect`. Passwords are never saved ([#9](https://github.com/sibasismukherjee/pgview/issues/9))
- **Query timeout:** every query is stopped after 60 seconds by default, also behind pgBouncer in transaction mode ([#36](https://github.com/sibasismukherjee/pgview/issues/36))
- `pgview add-connection` saves a connection from a script
- **Demo kit:** `demo/start.sh` starts a local PostgreSQL with sample data and opens it in pgview

**Fixes**
- `numeric`, JSON, date, time, and other values are shown and exported as in `psql` ([#41](https://github.com/sibasismukherjee/pgview/issues/41))
- The row editor only changes the selected row. In v0.4.0 to v0.6.0, saving a row could also change other rows when the primary key has several columns or is missing ([#39](https://github.com/sibasismukherjee/pgview/issues/39))
- The audit restore file undoes changes on the right table and covers every inserted row. pgview warns when a change cannot be undone ([#37](https://github.com/sibasismukherjee/pgview/issues/37))

**Upgrade notes**
- Queries that take longer than 60 seconds are now stopped. Set `query_timeout` in `~/.pgview/config.yml` to allow more time
- `pgview` without connection flags opens the connection picker instead of prompting
- Review restore files written by v0.5.0 to v0.6.0 before you run them: they can target the wrong table
- Rows of tables without a primary key, and SQL editor results, can no longer be edited in the row viewer. Use the SQL editor
- The SQL editor only asks for confirmation above `dml_confirm_threshold` (50 rows), and no longer before every write. Set it to `-1` to always be asked
- Exported timestamps and dates have a new format. Check scripts that read exported files

- **Binaries:** Linux and macOS, amd64 and arm64
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.7.0) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.6.0...v0.7.0)

---

## v0.6.0

**2026-03-31** · Documentation release. The application itself is unchanged.

**Highlights**
- README rewritten around real-world scenarios, with the full reference on the [documentation site](https://sibasismukherjee.github.io/pgview.html)
- The install command always fetches the latest release
- New demo recording, and a note on using pgview from WSL2

**Upgrade notes:** none

- **Binaries:** Linux and macOS, amd64 and arm64
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.6.0) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.5.1...v0.6.0)

---

## v0.5.1

**2026-03-31** · Small additions to the data grid, and two fixes.

**Highlights**
- **SQL result bar:** the query behind the current result is shown above the grid
- **Clipboard copy:** `y` copies the selected cell or field, also inside tmux ([#14](https://github.com/sibasismukherjee/pgview/issues/14))

**Fixes**
- PostgreSQL arrays with a single element no longer show as blank
- Export no longer freezes the screen on large or filtered tables

**Upgrade notes:** none

- **Binaries:** Linux and macOS, amd64 and arm64
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.5.1) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.5.0...v0.5.1)

---

## v0.5.0

**2026-03-30** · Safer writes: log a session, undo it, and confirm large changes.

**Highlights**
- **Audit logging:** `Ctrl+A` or `-audit` logs every statement and writes a restore SQL file to undo the session ([#28](https://github.com/sibasismukherjee/pgview/issues/28), [#29](https://github.com/sibasismukherjee/pgview/issues/29))
- **DML confirmation:** pgview asks before a write that affects more than 50 rows; the threshold is configurable ([#30](https://github.com/sibasismukherjee/pgview/issues/30))
- **NULL display:** NULL shows as `∅` and an empty string as `''` ([#18](https://github.com/sibasismukherjee/pgview/issues/18))
- Table stats appear while scrolling the table list, and the last write stays visible above the footer

**Fixes**
- Saving in the row editor no longer builds an `UPDATE` with broken column names
- The restore file now covers statements with `WHERE` on its own line

**Upgrade notes**
- The `i` key is gone. Table stats are shown automatically
- Binaries are now named `pgview_<version>_<os>_<arch>`, for example `pgview_v0.5.0_linux_amd64`

- **Binaries:** Linux and macOS, amd64 and arm64
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.5.0) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.4.1...v0.5.0)

---

## v0.4.1

**2026-03-27** · Find tables faster, inspect their structure, and export data.

**Highlights**
- **Fuzzy table search:** `/` in the table list searches all schemas ([#10](https://github.com/sibasismukherjee/pgview/issues/10))
- **Export:** `E` writes the full result to CSV or JSON ([#11](https://github.com/sibasismukherjee/pgview/issues/11))
- **Schema browser:** `d` shows columns, indexes, constraints, and DDL ([#13](https://github.com/sibasismukherjee/pgview/issues/13))

**Upgrade notes**
- `/` in the table list opens the fuzzy search instead of a substring filter
- `d` opens the schema browser instead of the describe view

- **Binaries:** Linux amd64, macOS amd64 and arm64. There is no Linux arm64 binary for this release
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.4.1) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.4.0...v0.4.1)

---

## v0.4.0

**2026-03-27** · Edit rows in place and start queries from templates.

**Highlights**
- **Row viewer and editor:** `f` shows every column of a row; edit fields and save with `Ctrl+S`
- **SQL templates:** `Ctrl+T` in the SQL editor offers statements filled in with the table's real column names
- **Mouse and touchpad:** scroll through rows, and sideways through wide tables

**Fixes**
- The key hints are correct again after leaving the SQL editor

**Upgrade notes**
- `f` in the data view opens the row viewer instead of the single-cell popup

- **Binaries:** Linux and macOS, amd64 and arm64, with checksums
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.4.0) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.3.0...v0.4.0)

---

## v0.3.0

**2026-03-27** · Filter rows without SQL, with better help when you do write it.

**Highlights**
- **Filter DSL:** `/` in the data view accepts terms such as `status=active` and `amount>100`, and matches inside array and JSONB columns
- **Schema-aware completion:** `Tab` suggests tables, columns, and operators that fit the column type
- **Query history:** `Ctrl+R` lists the last 50 queries
- Three-column header with connection, key hints, and table stats

**Fixes**
- A filter without results no longer locks the keyboard
- pgBouncer: the simple query protocol is always used

**Upgrade notes**
- `=` and `!=` in filters match exactly. Use `col=%val%` for a substring

- **Binaries:** Linux and macOS, amd64 and arm64, as `.tar.gz` with checksums
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.3.0) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.2.1...v0.3.0)

---

## v0.2.1

**2026-03-26** · Bug fixes ([#5](https://github.com/sibasismukherjee/pgview/pull/5)).

**Fixes**
- `Tab` completion now works in the SQL editor
- pgview asks for the database name at startup instead of silently using `postgres`

**Upgrade notes:** none

- **Binaries:** Linux and macOS, amd64 and arm64, as `.tar.gz` with checksums
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.2.1) · [Changes](https://github.com/sibasismukherjee/pgview/compare/v0.2.0...v0.2.1)

---

## v0.2.0

**2026-03-26** · First published release.

**Highlights**
- Full-screen TUI with a table list, paginated data view, column details, and SQL editor
- `Tab` completion for SQL keywords and table names
- Cells coloured by type, and UUIDs shown in their standard form
- Password prompt without echo

**Upgrade notes**
- The experimental AI integration from earlier development builds was removed

- **Binaries:** Linux and macOS, amd64 and arm64, as `.tar.gz` with checksums
- **Links:** [Release](https://github.com/sibasismukherjee/pgview/releases/tag/v0.2.0)
