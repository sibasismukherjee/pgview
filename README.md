<p align="center">
  <img src="assets/logo.svg" width="400" alt="pgview logo"/>
</p>

<h1 align="center">pgview</h1>

<p align="center">
  A keyboard-driven terminal browser for PostgreSQL.<br/>
  Navigate tables, run queries, edit rows, and trace every change — without leaving your shell.
</p>

<p align="center">
  <a href="https://github.com/sibasismukherjee/pgview/actions/workflows/ci.yml"><img src="https://github.com/sibasismukherjee/pgview/actions/workflows/ci.yml/badge.svg" alt="CI"/></a>
  <a href="https://github.com/sibasismukherjee/pgview/releases/latest"><img src="https://img.shields.io/github/v/release/sibasismukherjee/pgview" alt="Release"/></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT License"/></a>
</p>

> **Full documentation, try-it guide, and keyboard reference →**
> **[sibasismukherjee.github.io/pgview.html](https://sibasismukherjee.github.io/pgview.html)**

---

<img src="assets/demo.gif" width="900" alt="pgview demo"/>

---

## Why pgview?

Most database GUIs are either too heavy (Electron, Java) or too bare (psql). pgview sits in the middle — fast enough to ssh into a prod box with, rich enough to actually get work done.

It was built for one job: **browse and modify PostgreSQL data quickly, safely, and without surprises.**

---

## Real-world scenarios

Here are a few situations where pgview earns its keep.

### 🔥 Incident response at 2am

An order pipeline is failing. You ssh into the prod box, launch pgview, and start digging.

```
# Filter orders that are in an unexpected state
/  status=failed amount>0
```

You spot the bad rows. Press `f` to open the row viewer, inspect every field, and confirm the issue. Switch to the SQL editor (`e`), turn on audit mode (`Ctrl+A`), and run the fix. Every statement — SELECT, UPDATE — is written to a log file with a **companion restore SQL file**. If anything goes wrong, run the restore file in reverse to undo the session. pgview prints the command with the right file name when you quit:

```bash
tac ~/.pgview/sessions/restore_mydb_20260331_091355_a1b2c3d4.sql | grep -v '^--' |
  psql -X -h db.example.com -p 5432 -U alice -d mydb -v ON_ERROR_STOP=1 --single-transaction -f -
```

pgview prints this command for every audit session when you quit. It undoes all changes or, after an error, none. Review the file first, and name one file: `restore_*.sql` would undo every session in the directory. On macOS, use `tail -r` instead of `tac`.

The restore file covers `INSERT`, `UPDATE`, and `DELETE`, including the rows of other tables that change through foreign keys (`ON DELETE` and `ON UPDATE` with `CASCADE`, `SET NULL`, or `SET DEFAULT`). Changes inside a transaction that you opened are added when you commit. pgview warns in the footer, and notes in the file, what it cannot undo:

- `TRUNCATE`, DDL, `MERGE`, `DO`, `CALL`, writes inside `WITH`, `ON CONFLICT DO UPDATE`, and several statements at once
- `INSERT` and `UPDATE` in a table without a primary key, and changes of the primary key itself
- Statements that change more than 1,000 rows, cascaded rows included
- Whatever triggers change in other places

pgview also asks for confirmation before any DML that touches more than 50 rows, with or without audit mode. It always asks for an `UPDATE` or `DELETE` without `WHERE`, and when it cannot tell how many rows change. The number is an estimate at first. If a write turns out to change more rows than the limit, pgview asks again before it commits, and `Esc` rolls it back. While that question is open, the changed rows stay locked for others. You won't accidentally UPDATE the whole table.

---

### 🔍 Understanding a schema you've never seen

New team, unfamiliar database. Press `/` to fuzzy-search across all schemas, find the table you care about, and press `d` to open the schema browser.

Four tabs — **Columns, Indexes, Constraints, DDL** — give you everything without writing a query. The DDL tab reconstructs the full `CREATE TABLE` with inline constraints and indexes. Views and materialized views work the same way.

---

### ✏️ Fixing data safely after a bad migration

A backfill ran with the wrong `WHERE` clause. You need to:

1. Find the affected rows — filter DSL: `col=bad_value`
2. Open the row viewer (`f`) and edit the field in-place
3. Save with `Ctrl+S` — pgview builds `UPDATE … WHERE pk = …` using the whole original PK, and saves only if exactly one row changes. If someone else has changed the same field in the meantime, pgview shows their value instead of overwriting it. The table needs a primary key
4. Copy a cell value to clipboard (`y`) to paste into your incident ticket

With audit mode on, the full before/after is logged. With DML confirmation enabled, large updates require explicit approval.

---

### 📊 Exploring data without writing SQL

Type `amount>100` in the filter bar. pgview translates it to a proper WHERE clause, shows the result count, and keeps the clause visible in the footer. Array columns match element-wise; JSONB columns support `@>` queries.

Or build the filter step by step: move to a column with `←` / `→`, press `F`, pick an operator, and type a value. Press `s` to sort by the column and `S` to add more sort levels. `x` removes the filter that you added last, and `c` clears all filters and the sort order.

---

### 🐢 Finding out why a query is slow

Press `Ctrl+X` in the SQL editor to see the query plan without running the query. Sequential scans, index scans, and other steps have their own colours. Press `a` to run the query with `EXPLAIN (ANALYZE, BUFFERS)`: steps that take a large share of the time are marked. `ANALYZE` is refused for statements that change data, and it runs in a read-only transaction.

Save queries that you need again with `Ctrl+S`, and find them by name with `Ctrl+P`. Text that you have not run is still there when you open the editor again.

When you run several statements at once, `[` and `]` switch between their results. The editor loads at most 10,000 rows per result (`sql_row_limit` in `config.yml`) and says when there are more.

---

### 📤 Pulling data for a post-mortem or handoff

The on-call is over. Now you need to send the affected rows to the product team.

Filter down to exactly the rows you care about — `status=failed created_at>2026-03-30` — then press `E`. pgview asks for format (`csv` or `json`) and a file path (pre-filled as `~/export_orders_<timestamp>.csv`). Hit Enter twice and the file is written.

The export of a table queries again **without `LIMIT` or `OFFSET`**, in a read-only transaction, so you always get every matching row, not just the current page. The export of a SQL result writes the rows that are loaded and never runs the statement again; pgview says so when the result has more rows. pgview asks before it replaces an existing file. NULL values become empty string in CSV and `null` in JSON. Hand the file off, attach it to the incident ticket, feed it into a notebook — it's just a file.

---

## Install

```bash
# Pre-built binary (macOS / Linux, amd64 + arm64)
TAG=$(curl -sfL "https://api.github.com/repos/sibasismukherjee/pgview/releases/latest" | grep '"tag_name"' | cut -d'"' -f4)
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -sfL "https://github.com/sibasismukherjee/pgview/releases/download/${TAG}/pgview_${TAG}_${OS}_${ARCH}" -o pgview
chmod +x pgview && sudo mv pgview /usr/local/bin/

# Build from source
git clone https://github.com/sibasismukherjee/pgview.git && cd pgview
make install   # installs to $(go env GOPATH)/bin
```

**Requires:** Go 1.25+ (source build only). No runtime dependencies.

> **Windows:** All commands work inside [WSL2](https://learn.microsoft.com/en-us/windows/wsl/install).
> Install the Linux binary and run `pgview` from the WSL2 terminal.

---

## Connect

```bash
pgview                                                      # pick a saved connection
pgview -url myhost:5432 -username alice -dbname orders      # explicit flags
pgview -url "postgres://alice:secret@localhost/orders"       # full DSN
pgview -url localhost -sslmode disable -audit               # local dev + audit on
```

If you give some connection flags but leave out others, pgview prompts for what is missing in both the flags and the URL (password input is hidden). A flag wins over the same part of the URL. Without `-sslmode`, the `sslmode` of the URL applies, and other URL parameters are kept.

### Saved connections

Running `pgview` with no connection flags opens the connection picker. Press `a` to add your first connection.

| Key | Action |
|---|---|
| `↑` / `↓` | Move selection |
| `Enter` | Connect (asks for the password) |
| `a` / `e` / `d` | Add / edit / delete a connection |
| `Esc` | Quit at startup; go back during a session. Cancels a connection attempt in progress. At startup, the first `Esc` after an error only clears the message |

To switch database without restarting, press `Ctrl+N` or type `:connect` in the table list, data view, or schema browser. The current connection stays open until the new one succeeds. If audit logging is on, each connection gets its own audit log and restore file.

Connections can also be added from a script:

```console
$ pgview add-connection --name staging --host db.example.com --user alice --dbname orders
Saved connection "staging" to /home/alice/.pgview/connections.json
```

Optional flags: `--port` (default 5432), `--dbname` (default postgres), `--sslmode` (default prefer), and `--query-timeout` (see [Query timeout](#query-timeout)).

Connections are stored in `~/.pgview/connections.json`:

```json
{
  "connections": [
    {
      "name": "staging",
      "host": "db.example.com",
      "port": 5432,
      "dbname": "orders",
      "user": "alice",
      "sslmode": "prefer"
    }
  ]
}
```

`name`, `host`, and `user` are required. **Passwords are never saved**: pgview asks each time you connect.

### Query timeout

Queries run in the background: `Esc` or `Ctrl+C` cancels the running one on the server. Every query, read or write, is stopped after **60 seconds**, so an accidental full scan on a big table does not keep running. A stopped write is rolled back. An export that times out is retried once.

Change the limit in one of these places. The first one that is set wins:

1. `-query-timeout 5m` on the command line, for all connections in that session
2. The connection's **Query timeout** field in the picker, `--query-timeout` of `add-connection`, or `"query_timeout": "10s"` in `connections.json`
3. `query_timeout: 30s` in `~/.pgview/config.yml`

Use `0` for no limit. A plain number means seconds.

### Configuration file

`~/.pgview/config.yml` is optional and holds simple `key: value` lines:

```yaml
query_timeout: 30s          # default 60s
dml_confirm_threshold: 100  # default 50; 0 never asks, -1 always asks
audit_dir: ~/audit          # default ~/.pgview/sessions
sql_row_limit: 50000        # default 10000 rows per result in the SQL editor; 0 loads all
```

pgview does not start with a setting that it does not know or cannot read, and names the line.

This also works behind pgBouncer in transaction mode, where `SET statement_timeout` does not stick between statements: pgview asks the server to cancel the query instead of relying on session state. If the server does not respond to that within 5 seconds, pgview closes the connection. Reconnect with `Ctrl+N`, and check whether a write was applied.

---

## Key features

| | |
|---|---|
| **Connection manager** | Save named connections, pick one at startup, and switch with `Ctrl+N` or `:connect` — passwords are never stored |
| **Query timeout** | Stops any query after 60 seconds by default, also behind pgBouncer in transaction mode — configurable per connection |
| **Help** | `?` lists the keys of the current view |
| **Filter DSL** | `col=val`, `col=%sub%`, `col>val`, free text — array and JSONB columns match element-wise |
| **Filter builder** | `F` builds a filter for the current column: pick an operator, type a value. Active filters are listed above the rows |
| **Sorting** | `s` sorts by the current column, `S` adds up to three sort levels. Exports keep the order |
| **SQL editor** | Full-screen editor with schema-aware `Tab` completion and a template panel pre-filled with real column names |
| **Query plans** | `Ctrl+X` shows the plan of the query in the editor, `a` runs it with `EXPLAIN ANALYZE` and marks slow steps |
| **Bookmarks** | `Ctrl+S` saves the query under a name, `Ctrl+P` searches the saved queries. Stored in `~/.pgview/bookmarks.json` |
| **SQL result bar** | The query that produced the current result is always visible above the data grid |
| **Row viewer & editor** | Open any row with `f`, edit any field, save with `Ctrl+S` — NULL and empty string are visually distinct |
| **Audit logging** | `Ctrl+A` logs every statement to a file; a companion restore SQL file lets you undo changes, including rows changed through foreign keys |
| **DML confirmation** | Configurable row threshold — pgview asks before any write that touches more than N rows, and checks the real number before the commit. `-1` asks before every write, also in the row viewer |
| **Transactions** | `BEGIN` in the SQL editor works as expected. The header shows an open or failed transaction, and pgview asks before you leave it |
| **Schema browser** | `d` opens a 4-tab panel: Columns, Indexes, Constraints, and the DDL as SQL that you can run |
| **Fuzzy table search** | `/` from the table list searches across all schemas instantly |
| **Export** | `E` writes all rows of the table or SQL result to CSV or JSON, without the page limit. JSON keeps numbers, booleans, nested JSON, and the column order |
| **Clipboard copy** | `y` copies the value in the current column; tmux paste buffer used automatically inside a tmux session |
| **Mouse & touchpad** | Vertical scroll moves row selection; horizontal swipe pans wide result sets |

---

## Contributing

1. Open or find an [issue](https://github.com/sibasismukherjee/pgview/issues) first — avoids duplicate work
2. Fork → branch from `main` → PR
3. Run `make test lint` locally — CI blocks on failures

See [RELEASE.md](RELEASE.md) for the release history, and [CONTRIBUTING.md](CONTRIBUTING.md) for code style, commit format, and the full pipeline checklist.

---

## License

MIT — see [LICENSE](LICENSE).
