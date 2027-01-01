# Filter DSL

The `/` filter in the data view accepts a mini-language. Multiple terms are AND-ed together.

---

## Syntax

| Input | Behaviour |
|-------|-----------|
| `col=val` | Exact match — `'val' = ANY(col)` for arrays, `ILIKE 'val'` for scalars |
| `col=%val%` | Substring match — element-wise for arrays |
| `col=val%` | Prefix match |
| `col=%val` | Suffix match |
| `col!=val` | Negation — excludes rows where col matches val |
| `col>val` | Greater-than comparison (numeric / date) |
| `col>=val` | Greater-than-or-equal |
| `col<val` | Less-than |
| `col<=val` | Less-than-or-equal |
| `name="john doe"` | Quote values containing spaces |
| `freetext` | Search across **all** columns with `ILIKE '%freetext%'` |

---

## Examples

```
# Rows where status is exactly 'active'
status=active

# Rows where name contains 'alice'
name=%alice%

# Orders over $100 placed after 2024-01-01
amount>100 created_at>2024-01-01

# Tags array contains 'platform'
tags=platform

# Free text across all columns
alice
```

---

## Array and JSONB columns

Array columns (`text[]`, `int[]`, etc.) are matched element-wise:

- `tags=platform` → matches any row where `'platform' = ANY(tags)`
- `tags=%plat%` → matches any row where any element of `tags` contains `plat`

JSONB columns are cast to text before matching.

---

## Filter builder

Press `F` to build a filter without typing the syntax. It starts with the current column, which you choose with `←` / `→`. Select the operator with `↑` / `↓`, type a value, and press `Enter`.

| Operator | Behaviour |
|----------|-----------|
| `=`, `!=` | Exact comparison, case-sensitive. For arrays and JSONB arrays: contains / does not contain the element |
| `LIKE` | Case-insensitive. Matches the value anywhere, unless it contains a `%` |
| `>`, `<`, `>=`, `<=` | Comparison in the type of the column |
| `IS NULL`, `IS NOT NULL` | No value |

Each filter is shown above the rows. They are AND-ed with each other and with the `/` filter. A filter that the database rejects, such as text for a numeric column, is reported and not applied. `c` clears all filters and the sort order.

---

## Notes

- All string comparisons of the `/` filter use `ILIKE` (case-insensitive).
- Numeric and date comparisons cast the column appropriately.
- The generated `WHERE` clause is shown in the footer of the data view.
- Press `/` and then `Esc` to clear the `/` filter. `Esc` in the data view returns to the table list and clears everything.
