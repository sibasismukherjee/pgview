package tui

import (
	"regexp"
	"strings"
)

// sqlToken is one lexical element of a SQL text. Comments and whitespace
// produce no tokens.
type sqlToken struct {
	text       string
	start, end int  // byte offsets in the SQL text
	depth      int  // nesting level of () and []; a bracket has its outer level
	word       bool // unquoted identifier or keyword
}

func (t sqlToken) is(keyword string) bool {
	return t.word && strings.EqualFold(t.text, keyword)
}

func (t sqlToken) isIdent() bool { return t.word || strings.HasPrefix(t.text, `"`) }

// name returns the identifier as PostgreSQL stores it.
func (t sqlToken) name() string {
	if t.word {
		return strings.ToLower(t.text)
	}
	return strings.ReplaceAll(strings.Trim(t.text, `"`), `""`, `"`)
}

var reDollarTag = regexp.MustCompile(`^\$([A-Za-z_\x80-\xff][A-Za-z0-9_\x80-\xff]*)?\$`)

func isWordStart(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isWordByte(c byte) bool { return isWordStart(c) || c == '$' || (c >= '0' && c <= '9') }

// tokenizeSQL splits sql into tokens, so that keywords can be told apart from
// the contents of strings, quoted identifiers, comments, and subqueries.
func tokenizeSQL(sql string) []sqlToken {
	var toks []sqlToken
	depth := 0
	for i := 0; i < len(sql); {
		c := sql[i]
		end := i + 1
		word := false
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
			continue
		case strings.HasPrefix(sql[i:], "--"):
			nl := strings.IndexByte(sql[i:], '\n')
			if nl < 0 {
				return toks
			}
			i += nl
			continue
		case strings.HasPrefix(sql[i:], "/*"):
			i = skipBlockComment(sql, i)
			continue
		case c == '\'':
			end = skipQuoted(sql, i, false)
		case (c == 'e' || c == 'E') && strings.HasPrefix(sql[i+1:], "'"):
			end = skipQuoted(sql, i+1, true)
		case c == '"':
			end = skipQuoted(sql, i, false)
		case c == '$' && reDollarTag.MatchString(sql[i:]):
			tag := reDollarTag.FindString(sql[i:])
			end = len(sql)
			if n := strings.Index(sql[i+len(tag):], tag); n >= 0 {
				end = i + 2*len(tag) + n
			}
		case isWordStart(c):
			word = true
			for end < len(sql) && isWordByte(sql[end]) {
				end++
			}
		case (c == ')' || c == ']') && depth > 0:
			depth--
		}
		toks = append(toks, sqlToken{text: sql[i:end], start: i, end: end, depth: depth, word: word})
		if c == '(' || c == '[' {
			depth++
		}
		i = end
	}
	return toks
}

// skipBlockComment returns the offset after the (nestable) comment at i.
func skipBlockComment(sql string, i int) int {
	level := 0
	for i < len(sql) {
		switch {
		case strings.HasPrefix(sql[i:], "/*"):
			level++
			i += 2
		case strings.HasPrefix(sql[i:], "*/"):
			level--
			i += 2
			if level == 0 {
				return i
			}
		default:
			i++
		}
	}
	return i
}

// skipQuoted returns the offset after the quoted text at i. A doubled quote
// stands for the quote itself.
func skipQuoted(sql string, i int, backslash bool) int {
	quote := sql[i]
	for i++; i < len(sql); i++ {
		switch {
		case backslash && sql[i] == '\\':
			i++
		case sql[i] == quote:
			if i+1 < len(sql) && sql[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(sql)
}

// dmlStatement holds the parts of an INSERT, UPDATE, or DELETE that are needed
// to undo it.
type dmlStatement struct {
	table        string   // as written, possibly schema-qualified and quoted
	target       string   // table with ONLY and alias, for use in a FROM clause
	set          []string // UPDATE: assigned columns
	from         string   // UPDATE … FROM or DELETE … USING items
	where        string   // condition without the keyword
	end          int      // offset after the statement, before any semicolon
	hasReturning bool
	upsert       bool // INSERT … ON CONFLICT DO UPDATE
	multiple     bool // more statements follow
}

// parseTable reads "[ONLY] name [*] [[AS] alias]" at toks[i]. stop lists the
// keywords that can follow and are therefore not an alias.
func parseTable(sql string, toks []sqlToken, i int, stop ...string) (table, target string, next int, ok bool) {
	first := i
	if i < len(toks) && toks[i].is("ONLY") {
		i++
	}
	var parts []string
	for i < len(toks) && toks[i].isIdent() {
		parts = append(parts, toks[i].text)
		i++
		if i >= len(toks) || toks[i].text != "." {
			break
		}
		i++
	}
	if len(parts) == 0 {
		return "", "", i, false
	}
	if i < len(toks) && toks[i].text == "*" {
		i++
	}
	if i < len(toks) && toks[i].is("AS") {
		i++
	}
	if i < len(toks) && toks[i].isIdent() {
		alias := true
		for _, kw := range stop {
			alias = alias && !toks[i].is(kw)
		}
		if alias {
			i++
		}
	}
	return strings.Join(parts, "."), sql[toks[first].start:toks[i-1].end], i, true
}

// parseDML reads an INSERT, UPDATE, or DELETE. ok is false for anything else.
func parseDML(sql string) (st dmlStatement, ok bool) {
	toks := tokenizeSQL(sql)
	for i, t := range toks {
		if t.text == ";" {
			for _, rest := range toks[i:] {
				st.multiple = st.multiple || rest.text != ";"
			}
			toks = toks[:i]
			break
		}
	}
	if len(toks) < 2 {
		return st, false
	}
	st.end = toks[len(toks)-1].end

	i := 1
	switch {
	case toks[0].is("INSERT") && toks[1].is("INTO"):
		i++
		st.table, _, i, ok = parseTable(sql, toks, i, "DEFAULT", "VALUES", "SELECT", "TABLE", "WITH", "OVERRIDING")
	case toks[0].is("DELETE") && toks[1].is("FROM"):
		i++
		st.table, st.target, i, ok = parseTable(sql, toks, i, "USING", "WHERE", "RETURNING")
	case toks[0].is("UPDATE"):
		st.table, st.target, i, ok = parseTable(sql, toks, i, "SET")
		ok = ok && i < len(toks) && toks[i].is("SET")
	}
	if !ok {
		return st, false
	}

	// Split the rest into its top-level clauses.
	clause, from := "", i
	finish := func(to int) {
		if from >= to {
			return
		}
		text := sql[toks[from].start:toks[to-1].end]
		switch clause {
		case "SET":
			st.set = assignedColumns(toks[from:to])
		case "FROM", "USING":
			st.from = text
		case "WHERE":
			st.where = text
		}
	}
	insert := toks[0].is("INSERT")
	for ; i < len(toks); i++ {
		t := toks[i]
		if t.depth > 0 || !t.word {
			continue
		}
		if insert {
			st.hasReturning = st.hasReturning || t.is("RETURNING")
			st.upsert = st.upsert || (t.is("UPDATE") && toks[i-1].is("DO"))
			continue
		}
		starts := t.is("RETURNING") || t.is("WHERE") || t.is("SET") || t.is("USING") ||
			(t.is("FROM") && !toks[i-1].is("DISTINCT")) // IS DISTINCT FROM
		// A JOIN in the FROM or USING items can have its own USING (…).
		if starts && t.is("USING") && clause != "" {
			starts = false
		}
		if starts {
			finish(i)
			clause, from = strings.ToUpper(t.text), i+1
			st.hasReturning = st.hasReturning || t.is("RETURNING")
		}
	}
	finish(len(toks))
	return st, true
}

// assignedColumns returns the target columns of "a = 1, (b, c) = (2, 3)".
func assignedColumns(toks []sqlToken) []string {
	var cols []string
	itemStart := true
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch {
		case itemStart && t.text == "(":
			for i++; i < len(toks) && toks[i].text != ")"; i++ {
				if toks[i].isIdent() {
					cols = append(cols, toks[i].name())
				}
			}
		case itemStart && t.isIdent():
			cols = append(cols, t.name())
		}
		itemStart = t.depth == 0 && t.text == ","
	}
	return cols
}

// statementTable returns the schema and table that sql is about, as written:
// the target of a write, or the first table of a query. The schema is empty
// when the SQL does not name one.
func statementTable(sql string) (schema, table string) {
	toks := tokenizeSQL(sql)
	at := -1
	for i, t := range toks {
		if t.text == ";" {
			break
		}
		if t.depth == 0 && (t.is("FROM") || t.is("INTO")) ||
			i == 0 && (t.is("UPDATE") || t.is("TRUNCATE")) {
			at = i + 1
			if at < len(toks) && toks[0].is("TRUNCATE") && toks[at].is("TABLE") {
				at++
			}
			break
		}
	}
	if at < 0 {
		return "", ""
	}
	name, _, _, ok := parseTable(sql, toks, at)
	if !ok {
		return "", ""
	}
	parts := tokenizeSQL(name)
	table = parts[len(parts)-1].name()
	if len(parts) >= 3 {
		schema = parts[len(parts)-3].name()
	}
	return schema, table
}

// changesDatabase reports whether a statement that dmlStmtType does not know
// can change the database: DDL, MERGE, CALL, or a WITH that contains a write.
func changesDatabase(sql string) bool {
	toks := tokenizeSQL(sql)
	if len(toks) == 0 {
		return false
	}
	analyze := false
	for _, t := range toks {
		analyze = analyze || t.is("ANALYZE") || t.is("ANALYSE")
	}
	switch strings.ToUpper(toks[0].text) {
	case "SELECT", "TABLE", "VALUES", "SHOW", "SET", "RESET", "DISCARD", "(",
		"BEGIN", "START", "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE",
		"DECLARE", "PREPARE", "DEALLOCATE", "LOCK", "VACUUM", "ANALYZE", "REINDEX", "CLUSTER", "CHECKPOINT", "LISTEN", "NOTIFY", "UNLISTEN", "FETCH", "CLOSE":
		return false
	case "EXPLAIN":
		if !analyze {
			return false
		}
	case "WITH":
	default:
		return true
	}
	for i, t := range toks[1:] {
		prev := toks[i]
		if (t.is("INSERT") || t.is("UPDATE") || t.is("DELETE") || t.is("MERGE")) &&
			(t.depth == 0 || prev.text == "(") && !prev.is("FOR") && !prev.is("DO") {
			return true
		}
	}
	return false
}
