# Filter DSL

The `/` filter in the data view accepts a mini-language. Multiple terms are AND-ed together.

---

## Syntax

| Input | Behaviour |
|-------|-----------|
| `col=val` | The whole value matches. For arrays: one element matches |
| `col=%val%` | Substring match — element-wise for arrays |
| `col=val%` | Prefix match |
| `col=%val` | Suffix match |
| `col!=val`, `col<>val` | Every other row, including rows where col is NULL |
| `col=` | The value is an empty string |
| `col>val` | Greater-than comparison (numeric / date) |
| `col>=val` | Greater-than-or-equal |
| `col<val` | Less-than |
| `col<=val` | Less-than-or-equal |
| `name="john doe"` | Quote values containing spaces |
| `"Full Name"=val` | Quote column names containing spaces or operators |
| `freetext` | Search across **all** columns |
| `"a=b"` | Quote text that contains `=`, `<`, or `>` to search for it |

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

- `tags=platform` → matches any row where an element of `tags` is `platform`, in upper or lower case
- `tags=%plat%` → matches any row where any element of `tags` contains `plat`

- `tags!=platform` → matches any row where no element is `platform`, including rows where `tags` is empty or NULL

`json` and `jsonb` columns match on their text. A single string matches without its quotes, and in an array each element is tried as well:

- `meta=platform` → matches `"platform"` and `["platform", "other"]`
- `meta=%platform%` → also matches `{"team": "platform"}`

---

## Filter builder

Press `F` to build a filter without typing the syntax. It starts with the current column, which you choose with `←` / `→`. Select the operator with `↑` / `↓`, type a value, and press `Enter`.

| Operator | Behaviour |
|----------|-----------|
| `=`, `!=` | Exact comparison, case-sensitive. For arrays and JSONB arrays: contains / does not contain the element. `!=` includes rows without a value (NULL) |
| `LIKE` | Case-insensitive. Matches the value anywhere, unless it contains a `%` |
| `>`, `<`, `>=`, `<=` | Comparison in the type of the column |
| `IS NULL`, `IS NOT NULL` | No value |

Each filter is shown above the rows. They are AND-ed with each other and with the `/` filter. A filter that the database rejects, such as text for a numeric column, is reported and not applied. `c` clears all filters and the sort order.

---

## Notes

- `=` and `!=` of the `/` filter ignore upper and lower case. `%` stands for any text; every other character, such as `_`, stands for itself.
- A column name matches exactly first, and otherwise in any case.
- A filter with an unknown column, or one that pgview or the database cannot read, is reported. The rows and the previous filter stay.
- Numeric and date comparisons cast the column appropriately.
- The generated `WHERE` clause is shown in the footer of the data view.
- Press `/` and then `Esc` to clear the `/` filter. `Esc` in the data view returns to the table list and clears everything.
