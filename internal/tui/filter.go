package tui

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// parseFilter converts a user filter string into a SQL WHERE clause fragment
// (no "WHERE" keyword). Returns "" if input is blank.
//
// Syntax (terms are whitespace-separated and AND-ed together):
//
//	col=val    → "col"::text ILIKE 'val'   (exact; use col=%val% for substring)
//	col!=val   → the opposite, including rows where col is NULL
//	col>val    → "col" > 'val'             (also <, >=, <=)
//	freetext   → col1::text ILIKE '%freetext%' OR col2::text ILIKE '%freetext%' …
//
// Column names and values with spaces go in double quotes. A term with an
// operator and no such column is an error, and never a free-text search: an
// empty result would look like an answer.
//
// For = and !=, wildcards are NOT added automatically — include % yourself:
//
//	tags=eg      → exact match (ILIKE 'eg')
//	tags=%eg%    → substring match (ILIKE '%eg%')
//	tags=eg%     → prefix match (ILIKE 'eg%')
//
// All values are safely escaped to prevent SQL injection.
func parseFilter(input string, columns []columnInfo) (string, error) {
	tokens, err := tokeniseFilter(strings.TrimSpace(input))
	if err != nil {
		return "", err
	}
	var clauses []string
	for _, tok := range tokens {
		clause, err := filterTokenToSQL(tok, columns)
		if err != nil {
			return "", err
		}
		if clause != "" {
			clauses = append(clauses, clause)
		}
	}
	return strings.Join(clauses, " AND "), nil
}

// tokeniseFilter splits input on whitespace while respecting double-quoted values.
// e.g. `name="john doe" age>30` → ["name=\"john doe\"", "age>30"]
func tokeniseFilter(s string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	inQuote := false
	for _, ch := range s {
		switch {
		case ch == '"' && !inQuote:
			inQuote = true
			cur.WriteRune(ch)
		case ch == '"' && inQuote:
			inQuote = false
			cur.WriteRune(ch)
		case (ch == ' ' || ch == '\t') && !inQuote:
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(ch)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	if inQuote {
		return nil, errors.New("the filter has a double quote that is not closed")
	}
	return tokens, nil
}

// opRegex matches `column op value`. The column is in double quotes, or has
// neither quotes nor an operator.
var opRegex = regexp.MustCompile(`^(?:"((?:[^"]|"")+)"|([^"=<>!]+))(>=|<=|!=|<>|>|<|=)(.*)$`)

// unquote removes the double quotes around s, if there are any.
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}

// findColumn returns the column called name. An exact match wins over one that
// differs in case.
func findColumn(name string, columns []columnInfo) (columnInfo, bool) {
	for _, c := range columns {
		if c.Name == name {
			return c, true
		}
	}
	for _, c := range columns {
		if strings.EqualFold(c.Name, name) {
			return c, true
		}
	}
	return columnInfo{}, false
}

// knownArrayOIDs is the set of PostgreSQL built-in array type OIDs.
// When a column has one of these OIDs, filters use unnest() for element-wise
// matching rather than casting the whole array to text.
var knownArrayOIDs = map[uint32]bool{
	1000: true, // _bool
	1001: true, // _bytea
	1005: true, // _int2
	1007: true, // _int4
	1009: true, // _text
	1014: true, // _bpchar
	1015: true, // _varchar
	1016: true, // _int8
	1021: true, // _float4
	1022: true, // _float8
	1182: true, // _date
	1183: true, // _time
	1115: true, // _timestamp
	1185: true, // _timestamptz
	1231: true, // _numeric
	2951: true, // _uuid
}

func isArrayOID(oid uint32) bool { return knownArrayOIDs[oid] }

func filterTokenToSQL(tok string, columns []columnInfo) (string, error) {
	m := opRegex.FindStringSubmatch(tok)
	if m == nil {
		if text := unquote(tok); text != tok || !strings.ContainsAny(tok, "=<>") {
			return freeTextClause(text, columns), nil
		}
		return "", fmt.Errorf("cannot read the filter %s: use column=value, or put text to search for in double quotes", tok)
	}

	name, op, val := m[2], m[3], unquote(m[4])
	if m[1] != "" {
		name = strings.ReplaceAll(m[1], `""`, `"`)
	}
	col, ok := findColumn(name, columns)
	if !ok {
		return "", fmt.Errorf("there is no column %s: put a name with spaces, or text to search for, in double quotes", name)
	}
	qcol := pgIdent(col.Name)
	switch op {
	case "=":
		return matchText(qcol, col.OID, val), nil
	case "!=", "<>":
		return "(" + matchText(qcol, col.OID, val) + ") IS NOT TRUE", nil
	}
	return fmt.Sprintf("%s %s %s", qcol, op, sqlLiteral(val)), nil
}

// matchText returns a condition that compares col with val without regard to
// case. % in val is a wildcard. In arrays and JSON arrays, one element has to
// match.
func matchText(qcol string, oid uint32, val string) string {
	pattern := sqlLiteral(strings.NewReplacer(`\`, `\\`, `_`, `\_`).Replace(val))
	switch {
	case isArrayOID(oid):
		return fmt.Sprintf("EXISTS (SELECT 1 FROM unnest(%s) _t WHERE _t::text ILIKE %s)", qcol, pattern)
	case oid == oidJSONB || oid == oidJSON:
		// #>> '{}' gives the text of any value, and a string without its quotes.
		return fmt.Sprintf("(%s::jsonb #>> '{}' ILIKE %s OR CASE jsonb_typeof(%s::jsonb) WHEN 'array' THEN "+
			"EXISTS (SELECT 1 FROM jsonb_array_elements_text(%s::jsonb) _t WHERE _t ILIKE %s) END)", qcol, pattern, qcol, qcol, pattern)
	}
	return fmt.Sprintf("%s::text ILIKE %s", qcol, pattern)
}

// freeTextClause builds an OR-joined ILIKE across all known columns.
func freeTextClause(val string, columns []columnInfo) string {
	if len(columns) == 0 {
		return ""
	}
	lit := sqlLiteralLike(val)
	parts := make([]string, 0, len(columns))
	for _, c := range columns {
		parts = append(parts, fmt.Sprintf("%s::text ILIKE %s", pgIdent(c.Name), lit))
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// sqlLiteral wraps s as a SQL string literal with single-quote escaping.
func sqlLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// sqlLiteralLike wraps s as a SQL LIKE pattern '%s%' with proper escaping:
// single-quotes, backslashes (LIKE escape char), %, and _ are all escaped
// so user input is treated as a literal substring, not a pattern.
func sqlLiteralLike(s string) string {
	s = strings.ReplaceAll(s, "'", "''")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return fmt.Sprintf("'%%%s%%'", s)
}
