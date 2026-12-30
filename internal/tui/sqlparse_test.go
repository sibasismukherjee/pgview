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
		{`INSERT INTO t VALUES ($$;$$, $x$ ' $x$, E'\';'); DELETE FROM t`, dmlStatement{table: "t", multiple: true}},
	}
	for _, tc := range tests {
		got, ok := parseDML(tc.sql)
		if !ok {
			t.Errorf("parseDML(%q) failed", tc.sql)
			continue
		}
		if got.table != tc.want.table || (got.target != tc.want.target && tc.want.target != "") ||
			!slices.Equal(got.set, tc.want.set) || got.from != tc.want.from || got.where != tc.want.where ||
			got.hasReturning != tc.want.hasReturning || got.upsert != tc.want.upsert || got.multiple != tc.want.multiple {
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

func TestChangesDatabase(t *testing.T) {
	for sql, want := range map[string]bool{
		"":                                false,
		"SELECT 'DROP TABLE x'":           false,
		"(SELECT 1)":                      false,
		"SELECT * FROM t FOR UPDATE":      false,
		"EXPLAIN DELETE FROM t":           false,
		"EXPLAIN ANALYZE SELECT 1":        false,
		"EXPLAIN (ANALYZE) DELETE FROM t": true,
		"WITH x AS (SELECT 1) SELECT * FROM x FOR UPDATE":       false,
		"WITH x AS (DELETE FROM t RETURNING *) SELECT * FROM x": true,
		"WITH x AS (SELECT 1) UPDATE t SET a = 1":               true,
		"DROP TABLE t":                    true,
		"/* c */ MERGE INTO t USING u ON": true,
	} {
		if got := changesDatabase(sql); got != want {
			t.Errorf("changesDatabase(%q) = %v, want %v", sql, got, want)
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
