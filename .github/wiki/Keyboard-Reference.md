# Keyboard Reference

Complete key bindings for every view in pgview.

---

## Connection picker

Shown at startup when no connection flags are given. Opened with `Ctrl+N` or `:connect` from the table list, data view, or schema browser.

| Key | Action |
|-----|--------|
| `↑` / `↓` | Move selection |
| `Enter` | Connect (asks for the password) |
| `a` | Add a connection |
| `e` | Edit the selected connection |
| `d` | Delete the selected connection (type `y` to confirm) |
| `Esc` | Cancel a running connection attempt; otherwise go back, or quit at startup |

In the add / edit form: `Tab` moves between fields, `Ctrl+S` saves, `Esc` cancels.

---

## Table list

| Key | Action |
|-----|--------|
| `↑` / `↓` or scroll | Move selection (table stats auto-appear in header as you scroll) |
| `Enter` | View data rows |
| `d` | Open schema browser |
| `/` | Fuzzy search across all schemas and tables |
| `r` | Refresh list |
| `e` | Open SQL editor |
| `Ctrl+A` | Toggle audit logging |
| `Ctrl+N` or `:connect` | Switch connection |
| `q` | Quit |

---

## Data view

| Key | Action |
|-----|--------|
| `↑` / `↓` or scroll up/down | Move selection |
| `←` / `→` or click a header | Choose the current column, highlighted in the header |
| Scroll left / right | Pan columns horizontally |
| `n` / `p` | Next / previous page (200 rows per page) |
| `g` / `G` | Jump to top / bottom of current page |
| `/` | Open filter prompt (see [[Filter DSL]]) |
| `F` | Build a filter for the current column |
| `s` | Sort by the current column: ascending, descending, off |
| `S` | Add the current column as a further sort level (up to 3), or change its direction |
| `c` | Clear all filters and the sort order |
| `y` | Copy the value in the current column |
| `f` | Row viewer / editor |
| `d` | Open schema browser for this table |
| `E` | Export full result set to CSV or JSON |
| `r` | Re-run the current query |
| `e` | Open SQL editor (pre-filled with last query) |
| `Ctrl+A` | Toggle audit logging |
| `Ctrl+N` or `:connect` | Switch connection |
| `Esc` | Back to table list (clears filters and sort order) |

Sorted columns show their direction and level in the header, such as `amount ↓2`. Filters and sorting work on tables, not on the result of a query from the SQL editor.

---

## Filter builder

Opened with `F` from the data view.

| Key | Action |
|-----|--------|
| `↑` / `↓` | Change the operator |
| `Tab` / `Shift+Tab` | Move between value, column, and operator; the arrow keys change the highlighted one |
| `Enter` | Apply |
| `Esc` | Cancel |

---

## Row viewer / editor

Opened with `f` from the data view. Displays every column of the selected row in a two-column bordered table.

| Key | Action |
|-----|--------|
| `↑` / `↓` | Navigate fields |
| `e` / `Enter` | Edit the selected field (pre-filled with current value) |
| `Ctrl+S` | Save — runs `UPDATE … SET … WHERE pk = …` and refreshes |
| `Esc` | Close and return to data view |

Modified fields are highlighted in teal with an `(edited)` marker. Type `NULL` (any case) to set a field to NULL. NULL values show as `∅`; empty strings show as `''`. If the value already is the text `NULL`, it stays text until you change it.

---

## SQL editor

| Key | Action |
|-----|--------|
| `Ctrl+E` | Execute query |
| `Ctrl+X` | Show the query plan |
| `Ctrl+S` | Save the query as a bookmark |
| `Ctrl+P` | Open the bookmarks |
| `Tab` | Context-aware completion |
| `Ctrl+T` | Open templates panel |
| `Ctrl+R` | Open query history panel |
| `Ctrl+L` | Clear editor |
| `Esc` | Cancel and go back |

### Tab completion behaviour

Completion is clause-sensitive:

| Context | Suggestions |
|---------|-------------|
| After a column name | Type-matched operator (`LIKE` for text, `>=` for timestamps, `IS TRUE` for booleans, `@>` for arrays) |
| After `FROM` / `JOIN` | Table names in all schemas |
| In `SELECT` / `WHERE` | Column names for the current table |

---

## Query plan

Opened with `Ctrl+X` from the SQL editor. The query does not run: the plan is the estimate of `EXPLAIN`.

| Key | Action |
|-----|--------|
| `a` | Run the query with `EXPLAIN (ANALYZE, BUFFERS)` and show the measured plan |
| `↑` / `↓` / `←` / `→` | Scroll |
| `Esc` | Back to the editor |

Index scans are green, sequential scans orange, and other steps yellow. A step is marked as slow when it takes at least a quarter of the total time and 1 ms, without the time of the steps below it.

`ANALYZE` is refused for statements that change the database, and while a transaction is open. It runs in a read-only transaction, so a function called by the query cannot change data either.

---

## Bookmarks

Opened with `Ctrl+P` from the SQL editor. Bookmarks are stored in `~/.pgview/bookmarks.json` and are the same for all connections.

| Key | Action |
|-----|--------|
| Type any characters | Search by name |
| `↑` / `↓` | Navigate |
| `Enter` | Load the query into the editor |
| `Ctrl+D` | Delete the bookmark (type `y` to confirm) |
| `Esc` | Back to the editor |

---

## Templates panel

`Ctrl+T` opens the left-side templates panel. See [[SQL Templates]] for details on each template.

| Key | Action |
|-----|--------|
| `↑` / `↓` | Navigate templates |
| `Enter` | Load selected template into editor |
| `Esc` | Return to editor |

---

## Fuzzy table search

Opened with `/` from the table list.

| Key | Action |
|-----|--------|
| Type any characters | Filter tables by fuzzy match (subsequence) |
| `↑` / `↓` | Navigate results |
| `Enter` | Open selected table's data view |
| `Esc` | Close and return to table list |

Matched characters are highlighted in blue. Results ranked by match quality — consecutive character runs and word-boundary hits score higher.

---

## Schema browser

Opened with `d` from the table list or data view.

| Key | Action |
|-----|--------|
| `1` | Columns tab — name, type, nullability, default |
| `2` | Indexes tab — name, unique/primary flags, method, definition |
| `3` | Constraints tab — name, type (PK / FK / UNIQUE / CHECK), definition |
| `4` | DDL tab — reconstructed `CREATE TABLE` with constraints and indexes |
| `Tab` / `Shift+Tab` | Cycle forward / backward through tabs |
| `Enter` | View data rows for this table (not available on DDL tab) |
| `e` | Open SQL editor |
| `Ctrl+N` or `:connect` | Switch connection |
| `Esc` | Back to table list |
| `q` | Quit |

---

## Export

Opened with `E` (Shift+E) from the data view.

| Step | Prompt | Notes |
|------|--------|-------|
| 1 | `export format:` | Type `csv` or `json`, press `Enter` |
| 2 | `export to:` | Pre-filled with `~/export_<table>_<timestamp>.<ext>`; edit then `Enter` |

All rows of the table are written, not just the current page. For a SQL result, the rows on the screen are written and the statement does not run again. pgview asks before it replaces a file.

---

## While a query runs

Queries run in the background, and the footer shows how long they take.

| Key | Action |
|-----|--------|
| `Esc`, `Ctrl+C` | Cancel the query on the server |

Other keys do nothing until the query has finished. When a transaction is open, quitting and switching connection ask first.

---

## Mouse & touchpad

| Gesture | Action |
|---------|--------|
| Scroll up / down | Move row selection |
| Two-finger swipe left / right | Pan columns horizontally |

Works in the table list, data view, schema browser, and SQL results.
