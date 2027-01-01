package tui

import (
	"regexp"
	"slices"
	"strings"
)

// sqlKeywords ordered by frequency so topCompletion returns the most useful
// match first (e.g. "SELECT" before "SET" for prefix "S").
var sqlKeywords = []string{
	"SELECT", "FROM", "WHERE", "AND", "OR", "JOIN", "LEFT JOIN", "INNER JOIN",
	"ON", "GROUP BY", "ORDER BY", "HAVING", "LIMIT", "OFFSET",
	"INSERT INTO", "VALUES", "UPDATE", "SET", "DELETE FROM",
	"AS", "DISTINCT", "NOT", "IN", "NOT IN", "IS NULL", "IS NOT NULL",
	"LIKE", "ILIKE", "BETWEEN", "EXISTS", "NOT EXISTS",
	"CASE", "WHEN", "THEN", "ELSE", "END",
	"COUNT", "SUM", "AVG", "MIN", "MAX", "COALESCE", "NULLIF",
	"NOW", "CURRENT_TIMESTAMP", "RETURNING", "WITH",
	"UNION", "UNION ALL", "INTERSECT", "EXCEPT",
	"RIGHT JOIN", "FULL JOIN", "CROSS JOIN",
	"CREATE TABLE", "DROP TABLE", "ALTER TABLE", "ADD COLUMN", "DROP COLUMN",
	"BEGIN", "COMMIT", "ROLLBACK", "EXPLAIN", "EXPLAIN ANALYZE",
}

// wordAtCursor returns the word immediately before cursorPos and the byte
// offset at which that word starts within text. A quoted name is one word.
func wordAtCursor(text string, cursorPos int) (word string, start int) {
	for i := 0; i < cursorPos; i++ {
		switch c := text[i]; {
		case c == '"':
			if end := skipQuoted(text[:cursorPos], i, false); end < cursorPos || text[end-1] == '"' && end-i > 1 {
				i = end - 1
			} else {
				i = cursorPos // not closed yet, so the word continues
			}
		case isSQLSpace(c) || isSQLDelim(c):
			start = i + 1
		}
	}
	return text[start:cursorPos], start
}

var rePlainName = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)

// sqlName returns an identifier as it has to be written in SQL, with quotes only
// if it needs them.
func sqlName(name string) string {
	if rePlainName.MatchString(name) && !slices.Contains(reservedWords, name) {
		return name
	}
	return pgIdent(name)
}

// reservedWords cannot be the name of a table or column without quotes.
var reservedWords = strings.Fields(`all analyse analyze and any array as asc
	asymmetric authorization binary both case cast check collate collation column
	concurrently constraint create cross current_catalog current_date current_role
	current_schema current_time current_timestamp current_user default deferrable
	desc distinct do else end except false fetch for foreign freeze from full grant
	group having ilike in initially inner intersect into is isnull join lateral
	leading left like limit localtime localtimestamp natural not notnull null
	offset on only or order outer overlaps placing primary references returning
	right select session_user similar some symmetric system_user table tablesample
	then to trailing true union unique user using variadic verbose when where
	window with`)

// completes reports whether name continues word. Quotes do not matter.
func completes(name, word string) bool {
	plain := func(s string) string { return strings.ToUpper(strings.ReplaceAll(s, `"`, "")) }
	n, w := plain(name), plain(word)
	return n != w && strings.HasPrefix(n, w)
}

// topCompletion returns the best single completion for prefix: keywords first
// (in frequency order), then table names. Returns "" when there is no match
// or when the prefix already fully equals the completion.
func topCompletion(prefix string, tableNames []string) string {
	if prefix == "" {
		return ""
	}
	upper := strings.ToUpper(prefix)
	for _, kw := range sqlKeywords {
		if strings.HasPrefix(kw, upper) && kw != upper {
			return kw
		}
	}
	for _, name := range tableNames {
		if completes(name, prefix) {
			return name
		}
	}
	return ""
}
