package tui

import (
	"regexp"
	"slices"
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

// parseDML reads the first statement of sql if it is an INSERT, UPDATE, or
// DELETE. ok is false for anything else.
func parseDML(sql string) (st dmlStatement, ok bool) {
	toks := tokenizeSQL(sql)
	for i, t := range toks {
		if t.text == ";" {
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

// ── Statements ───────────────────────────────────────────────────────────────

// Kinds of statements that change the database and are not plain DML.
const (
	kindTruncate = "TRUNCATE"
	kindDDL      = "DDL"
)

// sqlStatement is one statement of a SQL text.
type sqlStatement struct {
	text string // without comments before it and the semicolon after it
	toks []sqlToken
	// kind is INSERT, UPDATE, DELETE, MERGE, TRUNCATE, DO, CALL, EXECUTE, COPY,
	// or DDL for a statement that can change the database, and "" for the rest.
	kind string
	// countable is set when the command tag says how many rows were changed.
	countable bool
}

// splitSQL returns the statements of sql, without empty ones.
func splitSQL(sql string) []sqlStatement {
	var stmts []sqlStatement
	toks := tokenizeSQL(sql)
	first, body := 0, 0 // body counts the open BEGIN ATOMIC and CASE
	for i := 0; i <= len(toks); i++ {
		if i < len(toks) {
			t := toks[i]
			switch {
			case t.is("ATOMIC") && i > first && toks[i-1].is("BEGIN") && toks[first].is("CREATE"):
				body++
			case body > 0 && t.is("CASE"):
				body++
			case body > 0 && t.is("END"):
				body--
			}
			if t.text != ";" || body > 0 {
				continue
			}
		}
		if i > first {
			st := sqlStatement{text: sql[toks[first].start:toks[i-1].end], toks: toks[first:i]}
			st.kind, st.countable = statementKind(st.toks)
			stmts = append(stmts, st)
		}
		first = i + 1
	}
	return stmts
}

// reads reports whether the statement is a plain query.
func (st sqlStatement) reads() bool {
	return st.kind == "" && len(st.toks) > 0 && slices.ContainsFunc([]string{"SELECT", "WITH", "TABLE", "VALUES"}, st.toks[0].is)
}

// writeKind returns the kind of the first statement that changes the database,
// or "". Plain DDL only counts when there is nothing else.
func writeKind(stmts []sqlStatement) string {
	kind := ""
	for _, st := range stmts {
		if st.kind != "" && (kind == "" || kind == kindDDL) {
			kind = st.kind
		}
	}
	return kind
}

// firstWrite returns the first token that makes toks a data-modifying statement:
// at the top level, or at the start of a WITH query.
func firstWrite(toks []sqlToken) (kind string, inWith bool) {
	for i, t := range toks {
		if !t.is("INSERT") && !t.is("UPDATE") && !t.is("DELETE") && !t.is("MERGE") {
			continue
		}
		if i > 0 {
			prev := toks[i-1]
			// SELECT … FOR [NO KEY] UPDATE, and the actions of other writes
			if prev.is("FOR") || prev.is("KEY") || prev.is("DO") || prev.is("THEN") || prev.is("ON") || t.depth > 0 && prev.text != "(" {
				continue
			}
		}
		if t.depth > 0 {
			inWith = true
			if kind == "" {
				kind = strings.ToUpper(t.text)
			}
			continue
		}
		return strings.ToUpper(t.text), inWith
	}
	return kind, inWith
}

// statementKind returns the fields kind and countable of a statement.
func statementKind(toks []sqlToken) (kind string, countable bool) {
	top := func(keyword string) bool {
		for _, t := range toks {
			if t.depth == 0 && t.is(keyword) {
				return true
			}
		}
		return false
	}
	switch first := strings.ToUpper(toks[0].text); first {
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		return first, true
	case "TRUNCATE", "DO", "CALL", "EXECUTE":
		return first, false
	case "WITH":
		kind, inWith := firstWrite(toks)
		if kind == "" && top("INTO") {
			return kindDDL, false
		}
		// The command tag only counts the rows of the main statement.
		return kind, kind != "" && !inWith
	case "SELECT":
		if top("INTO") {
			return kindDDL, false // creates a table
		}
		return "", false
	case "COPY":
		if top("FROM") {
			return first, false
		}
		kind, _ = firstWrite(toks)
		return kind, false
	case "EXPLAIN":
		i, analyze := 1, false
		for ; i < len(toks); i++ { // options, in parentheses or not
			t := toks[i]
			analyze = analyze || t.is("ANALYZE") || t.is("ANALYSE")
			if t.depth == 0 && t.text != "(" && t.text != ")" && !t.is("ANALYZE") && !t.is("ANALYSE") && !t.is("VERBOSE") {
				break
			}
		}
		if !analyze || i == len(toks) {
			return "", false
		}
		kind, _ = statementKind(toks[i:])
		return kind, false
	case "TABLE", "VALUES", "SHOW", "SET", "RESET", "DISCARD", "(",
		"BEGIN", "START", "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE",
		"DECLARE", "PREPARE", "DEALLOCATE", "LOCK", "VACUUM", "ANALYZE", "ANALYSE", "REINDEX", "CLUSTER", "CHECKPOINT",
		"LISTEN", "NOTIFY", "UNLISTEN", "FETCH", "MOVE", "CLOSE":
		return "", false
	}
	return kindDDL, false
}

// Transaction commands, as returned by txCommand.
const (
	txBegin      = "BEGIN"
	txCommit     = "COMMIT"
	txRollback   = "ROLLBACK"
	txSavepoint  = "SAVEPOINT"
	txRollbackTo = "ROLLBACK TO"
	txRelease    = "RELEASE"
)

// txCommand returns the transaction command of a statement, or "". name is the
// savepoint, and chain is set when a new transaction follows at once.
func (st sqlStatement) txCommand() (command, name string, chain bool) {
	toks := st.toks
	last := toks[len(toks)-1]
	chain = len(toks) > 1 && last.is("CHAIN") && !toks[len(toks)-2].is("NO")
	switch strings.ToUpper(toks[0].text) {
	case "BEGIN", "START":
		return txBegin, "", false
	case "COMMIT", "END":
		if len(toks) > 1 && toks[1].is("PREPARED") {
			return "", "", false
		}
		return txCommit, "", chain
	case "ROLLBACK", "ABORT":
		for _, t := range toks[1:] {
			if t.is("PREPARED") {
				return "", "", false
			}
			if t.is("TO") {
				return txRollbackTo, last.name(), false
			}
		}
		return txRollback, "", chain
	case "SAVEPOINT":
		return txSavepoint, last.name(), false
	case "RELEASE":
		return txRelease, last.name(), false
	}
	return "", "", false
}
