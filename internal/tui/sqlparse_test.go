package tui

import (
	"slices"
	"testing"
)

func TestParseDML(t *testing.T) {
	tests := []struct {
		sql  string
		want dmlStatement
	}{
		{
			`UPDATE users SET name = 'X' WHERE id = 1;`,
			dmlStatement{table: "users", target: "users", set: []string{"name"}, where: "id = 1"},
		},
		{
			"-- fix\nupdate only \"My Schema\".\"T\" * as x\nset \"Qty\" = 1, (B, c) = (2, 3), tags[1] = 'a, b'\n\twhere\tid in (select id from y where z = 1)\nreturning id",
			dmlStatement{
				table: `"My Schema"."T"`, target: `only "My Schema"."T" * as x`,
				set: []string{"Qty", "b", "c", "tags"}, where: "id in (select id from y where z = 1)", hasReturning: true,
			},
		},
		{
			`UPDATE a SET x = a.x IS DISTINCT FROM b.x FROM b JOIN c USING (id) WHERE a.id = b.id`,
			dmlStatement{table: "a", target: "a", set: []string{"x"}, from: "b JOIN c USING (id)", where: "a.id = b.id"},
		},
		{
			`UPDATE t SET note = 'WHERE; SET' -- WHERE id = 2`,
			dmlStatement{table: "t", target: "t", set: []string{"note"}},
		},
		{
			`DELETE FROM s.t USING u WHERE t.id = u.id`,
			dmlStatement{table: "s.t", target: "s.t", from: "u", where: "t.id = u.id"},
		},
		{`DELETE FROM t`, dmlStatement{table: "t", target: "t"}},
		{`INSERT INTO s.t AS x (a) VALUES (1), (2)`, dmlStatement{table: "s.t"}},
		{`INSERT INTO t SELECT * FROM u RETURNING *`, dmlStatement{table: "t", hasReturning: true}},
		{`INSERT INTO t VALUES (1) ON CONFLICT DO NOTHING`, dmlStatement{table: "t"}},
		{`INSERT INTO t VALUES (1) ON CONFLICT (id) DO UPDATE SET a = 1`, dmlStatement{table: "t", upsert: true}},
		{`INSERT INTO t VALUES ($$;$$, $x$ ' $x$, E'\';'); DELETE FROM t`, dmlStatement{table: "t"}},
	}
	for _, tc := range tests {
		got, ok := parseDML(tc.sql)
		if !ok {
			t.Errorf("parseDML(%q) failed", tc.sql)
			continue
		}
		if got.table != tc.want.table || (got.target != tc.want.target && tc.want.target != "") ||
			!slices.Equal(got.set, tc.want.set) || got.from != tc.want.from || got.where != tc.want.where ||
			got.hasReturning != tc.want.hasReturning || got.upsert != tc.want.upsert {
			t.Errorf("parseDML(%q)\n  got  %+v\n  want %+v", tc.sql, got, tc.want)
		}
	}
	for _, sql := range []string{"", "UPDATE", "SELECT 1", "TRUNCATE t", "DELETE t", "UPDATE t WHERE x", "INSERT INTO 'x'", "/* open"} {
		if got, ok := parseDML(sql); ok {
			t.Errorf("parseDML(%q) = %+v, want failure", sql, got)
		}
	}
}

func TestStatementEnd(t *testing.T) {
	sql := "INSERT INTO t VALUES ('--') ; -- done"
	st, ok := parseDML(sql)
	if got := sql[:st.end]; !ok || got != "INSERT INTO t VALUES ('--')" {
		t.Errorf("statement = %q, %v", got, ok)
	}
}

func TestStatementTable(t *testing.T) {
	for sql, want := range map[string][2]string{
		"UPDATE Orders SET a = 1":                     {"", "orders"},
		`DELETE FROM "S"."My.Table" WHERE id = 1`:     {"S", "My.Table"},
		"INSERT INTO s.t SELECT * FROM u":             {"s", "t"},
		"TRUNCATE TABLE s.t":                          {"s", "t"},
		"SELECT (SELECT 1 FROM x) FROM s.t JOIN u ON": {"s", "t"},
		"SELECT 1":                   {"", ""},
		"SELECT * FROM (SELECT 1) x": {"", ""},
	} {
		if schema, table := statementTable(sql); schema != want[0] || table != want[1] {
			t.Errorf("statementTable(%q) = %q, %q, want %q", sql, schema, table, want)
		}
	}
}

func TestSplitSQL(t *testing.T) {
	for _, tc := range []struct {
		sql  string
		want []string
	}{
		{"", nil},
		{"-- only a comment", nil},
		{" ; ;", nil},
		{"/* a */ SELECT ';' ; -- b;\n DELETE FROM t", []string{"SELECT ';'", "DELETE FROM t"}},
		{"DO $$ BEGIN DELETE FROM t; END $$; SELECT 1", []string{"DO $$ BEGIN DELETE FROM t; END $$", "SELECT 1"}},
		{"CREATE FUNCTION f() RETURNS int BEGIN ATOMIC SELECT CASE WHEN true THEN 1 END; SELECT 2; END; SELECT 3",
			[]string{"CREATE FUNCTION f() RETURNS int BEGIN ATOMIC SELECT CASE WHEN true THEN 1 END; SELECT 2; END", "SELECT 3"}},
		{"BEGIN; UPDATE t SET a = 1; END;", []string{"BEGIN", "UPDATE t SET a = 1", "END"}},
	} {
		var got []string
		for _, st := range splitSQL(tc.sql) {
			got = append(got, st.text)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("splitSQL(%q) = %q, want %q", tc.sql, got, tc.want)
		}
	}
}

func TestStatementKind(t *testing.T) {
	for _, tc := range []struct {
		sql, kind        string
		countable, where bool
	}{
		{"SELECT 'DROP TABLE x'", "", false, false},
		{"(SELECT 1)", "", false, false},
		{"SELECT * FROM t FOR NO KEY UPDATE", "", false, false},
		{"SELECT * INTO u FROM t", kindDDL, false, false},
		{"update t set a = 1 where id = 1", "UPDATE", true, true},
		{"-- why\nUPDATE t SET a = (SELECT 1 WHERE true)", "UPDATE", true, false},
		{"DELETE FROM t -- WHERE id = 1", "DELETE", true, false},
		{"INSERT INTO t VALUES (1) ON CONFLICT (a) DO UPDATE SET b = 1", "INSERT", true, false},
		{"/* c */ MERGE INTO t USING u ON true WHEN MATCHED THEN DELETE", "MERGE", true, false},
		{"TRUNCATE t", kindTruncate, false, false},
		{"DO $$ BEGIN DELETE FROM t; END $$", "DO", false, false},
		{"CALL p()", "CALL", false, false},
		{"EXECUTE s", "EXECUTE", false, false},
		{"COPY t FROM '/x'", "COPY", false, false},
		{"COPY t TO '/x'", "", false, false},
		{"COPY (DELETE FROM t RETURNING *) TO '/x'", "DELETE", false, false},
		{"EXPLAIN DELETE FROM t", "", false, false},
		{"EXPLAIN ANALYZE SELECT 1", "", false, false},
		{"EXPLAIN (ANALYZE, VERBOSE) DELETE FROM t", "DELETE", false, false},
		{"EXPLAIN ANALYZE VERBOSE UPDATE t SET a = 1", "UPDATE", false, false},
		{"WITH x AS (SELECT 1) SELECT * FROM x FOR UPDATE", "", false, false},
		{"WITH x AS (DELETE FROM t RETURNING *) SELECT * FROM x", "DELETE", false, false},
		{"WITH x AS (DELETE FROM t RETURNING *) INSERT INTO u SELECT * FROM x", "INSERT", false, false},
		{"WITH x AS (SELECT 1) UPDATE t SET a = 1 WHERE true", "UPDATE", true, true},
		{"DROP TABLE t", kindDDL, false, false},
		{"BEGIN", "", false, false},
	} {
		stmts := splitSQL(tc.sql)
		if len(stmts) != 1 {
			t.Errorf("%s: %d statements", tc.sql, len(stmts))
			continue
		}
		if st := stmts[0]; st.kind != tc.kind || st.countable != tc.countable || st.hasWhere() != tc.where {
			t.Errorf("%s: kind %q, countable %v, where %v", tc.sql, st.kind, st.countable, st.hasWhere())
		}
	}
	if got := writeKind(splitSQL("CREATE TABLE t (a int); SELECT 1; DELETE FROM t")); got != "DELETE" {
		t.Errorf("writeKind = %q, want DELETE", got)
	}
}

func TestTxCommand(t *testing.T) {
	for sql, want := range map[string][2]string{
		"begin":                   {txBegin, ""},
		"START TRANSACTION":       {txBegin, ""},
		"END":                     {txCommit, ""},
		"COMMIT AND CHAIN":        {txCommit, "chain"},
		"COMMIT AND NO CHAIN":     {txCommit, ""},
		"COMMIT PREPARED 'x'":     {"", ""},
		"ABORT":                   {txRollback, ""},
		"ROLLBACK TO SAVEPOINT A": {txRollbackTo, "a"},
		"SAVEPOINT \"A\"":         {txSavepoint, "A"},
		"RELEASE s":               {txRelease, "s"},
		"CHAIN":                   {"", ""},
		"SELECT 1":                {"", ""},
	} {
		command, name, chain := splitSQL(sql)[0].txCommand()
		if chain {
			name = "chain"
		}
		if command != want[0] || name != want[1] {
			t.Errorf("%s: %q %q, want %q", sql, command, name, want)
		}
	}
}

func TestAffectedRows(t *testing.T) {
	for tag, want := range map[string]int{"INSERT 0 3": 3, "UPDATE 12": 12, "TRUNCATE TABLE": -1, "": -1} {
		if got := affectedRows(tag); got != want {
			t.Errorf("affectedRows(%q) = %d, want %d", tag, got, want)
		}
	}
}
