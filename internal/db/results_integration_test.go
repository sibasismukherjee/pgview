//go:build integration

package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func queryAll(sql string, maxRows int, mayStop bool, before ...string) (results []*QueryResult, err error) {
	err = integClient.Exclusive(context.Background(), func(s *Session) error {
		for _, b := range before {
			if _, err := s.Query(b); err != nil {
				return err
			}
		}
		results, err = s.QueryAll(sql, maxRows, mayStop)
		if len(before) > 0 {
			return errors.Join(err, s.Finish("ROLLBACK"))
		}
		return err
	})
	return results, err
}

func TestQueryAll(t *testing.T) {
	results, err := queryAll("SELECT 1 AS a; -- x\nSELECT generate_series(1, 5) AS b; SET application_name = 'pgview'", 3, false)
	if err != nil || len(results) != 3 {
		t.Fatalf("%d results, %v", len(results), err)
	}
	if r := results[1]; len(r.Rows) != 3 || !r.Truncated || r.Tag != "SELECT 5" || results[0].Truncated || results[2].Tag != "SET" {
		t.Errorf("results = %+v %+v %+v", results[0], r, results[2])
	}
	if results, err := queryAll("SELECT generate_series(1, 3)", 3, true); err != nil || results[0].Truncated {
		t.Errorf("exactly the limit: %+v, %v", results, err)
	}
	if results, err := queryAll("-- nothing", 3, false); err != nil || len(results) != 1 {
		t.Errorf("comment: %v, %v", results, err)
	}
	if _, err := queryAll("SELECT 1; SELECT 1/0", 3, false); err == nil {
		t.Error("the error of the second statement is lost")
	}
}

func TestQueryAllStops(t *testing.T) {
	const slow = "SELECT g, pg_sleep(0.001) FROM generate_series(1, %) g"
	started := time.Now()
	results, err := queryAll(strings.Replace(slow, "%", "1000000", 1), 5, true)
	if err != nil || len(results[0].Rows) != 5 || !results[0].Truncated {
		t.Fatalf("results = %+v, %v", results, err)
	}
	if took := time.Since(started); took > 8*time.Second {
		t.Errorf("took %v", took)
	}
	if _, err := integClient.Query("SELECT 1"); err != nil {
		t.Errorf("connection is not usable: %v", err)
	}
	// In a transaction it has to complete: a cancel would end the transaction.
	results, err = queryAll(strings.Replace(slow, "%", "150", 1), 5, true, "BEGIN")
	if err != nil || results[0].Tag != "SELECT 150" {
		t.Errorf("in a transaction: %+v, %v", results, err)
	}
}

func TestConnectErrorShowsReason(t *testing.T) {
	host := envOr("PGHOST", "localhost") + ":" + envOr("PGPORT", "5432")
	_, err := Connect(host, envOr("PGUSER", "postgres"), envOr("PGPASSWORD", "postgres"), "no_such_database", "prefer")
	if err == nil || strings.Contains(err.Error(), "refused TLS") || !strings.Contains(err.Error(), "no_such_database") || strings.Contains(err.Error(), "\n") {
		t.Errorf("prefer: %v", err)
	}
	if _, err = Connect(host, envOr("PGUSER", "postgres"), envOr("PGPASSWORD", "postgres"), "postgres", "require"); err == nil || !strings.Contains(err.Error(), "refused TLS") {
		t.Errorf("require: %v", err)
	}
}

func TestDescribeTableTypes(t *testing.T) {
	for _, sql := range []string{
		"DROP TABLE IF EXISTS " + integSchema + ".kinds", "DROP DOMAIN IF EXISTS " + integSchema + ".code", "DROP TYPE IF EXISTS " + integSchema + ".mood",
		"CREATE DOMAIN " + integSchema + ".code AS varchar(3) NOT NULL",
		"CREATE TYPE " + integSchema + ".mood AS ENUM ('ok')",
		"CREATE TABLE " + integSchema + ".kinds (id int GENERATED ALWAYS AS IDENTITY, a text[], b varchar(20), c " + integSchema + ".mood, d " + integSchema + ".code, e timestamp(3), f serial, g int GENERATED ALWAYS AS (1 + 1) STORED, h int DEFAULT 7)",
	} {
		if _, err := integClient.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	want := [][]string{
		{"id", "integer", "integer", "NO", "", "int4", "YES", "IDENTITY"},
		{"a", "ARRAY", "text[]", "YES", "", "_text", "NO", ""},
		{"b", "character varying", "character varying(20)", "YES", "", "varchar", "NO", ""},
		{"c", "USER-DEFINED", integSchema + ".mood", "YES", "", "mood", "NO", ""},
		{"d", "character varying", integSchema + ".code", "NO", "", "varchar", "NO", ""},
		{"e", "timestamp without time zone", "timestamp(3) without time zone", "YES", "", "timestamp", "NO", ""},
		{"f", "integer", "integer", "NO", "*", "int4", "YES", ""},
		{"g", "integer", "integer", "YES", "", "int4", "YES", "GENERATED"},
		{"h", "integer", "integer", "YES", "7", "int4", "NO", ""},
	}
	r, err := integClient.DescribeTable(integSchema, "kinds")
	if err != nil || len(r.Rows) != len(want) {
		t.Fatalf("%v, %v", r, err)
	}
	for i, row := range r.Rows {
		for j, v := range row {
			if v != want[i][j] && want[i][j] != "*" {
				t.Errorf("%s, %s = %q, want %q", row[0], r.Columns[j], v, want[i][j])
			}
		}
	}
	// The same definition as in information_schema, apart from the full type.
	old, err := integClient.Query("SELECT column_name, data_type, is_nullable, COALESCE(column_default, ''), udt_name FROM information_schema.columns WHERE table_schema = '" + integSchema + "' AND table_name = 'kinds' ORDER BY ordinal_position")
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range old.Rows {
		got := r.Rows[i]
		if strings.Join(row, "|") != strings.Join([]string{got[0], got[1], got[3], got[4], got[5]}, "|") {
			t.Errorf("information_schema has %v, got %v", row, got)
		}
	}
}

// The list only has what information_schema.tables shows, and materialized views.
func TestListTablesMatches(t *testing.T) {
	const role = "pgview_listtest"
	for _, sql := range []string{
		"DROP TABLE IF EXISTS " + integSchema + ".secret, " + integSchema + ".part", "DROP MATERIALIZED VIEW IF EXISTS " + integSchema + ".mat",
		"DROP ROLE IF EXISTS " + role, "CREATE ROLE " + role, "GRANT USAGE ON SCHEMA " + integSchema + " TO " + role,
		"CREATE TABLE " + integSchema + ".secret (a int)", "CREATE TABLE " + integSchema + ".part (a int, b int)",
		"GRANT SELECT (a) ON " + integSchema + ".part TO " + role,
		"CREATE MATERIALIZED VIEW " + integSchema + ".mat AS SELECT 1 AS x",
		"CREATE TEMP TABLE pgview_temp (a int)",
	} {
		if _, err := integClient.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		_, _ = integClient.Exec("RESET ROLE")
		_, _ = integClient.Exec("DROP TABLE pgview_temp")
		_, _ = integClient.Exec("DROP OWNED BY " + role)
		_, _ = integClient.Exec("DROP ROLE " + role)
	}()
	for _, setRole := range []string{"RESET ROLE", "SET ROLE " + role} {
		if _, err := integClient.Exec(setRole); err != nil {
			t.Fatal(err)
		}
		list, err := integClient.ListTables()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		matviews := 0
		for _, row := range list.Rows {
			if row[2] == "MATERIALIZED VIEW" {
				matviews++
				continue
			}
			got = append(got, strings.Join(row, "|"))
		}
		want := ""
		r, err := integClient.Query("SELECT table_schema || '|' || table_name || '|' || table_type FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog', 'information_schema') ORDER BY table_schema COLLATE \"C\", table_name COLLATE \"C\"")
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range r.Rows {
			want += row[0] + "\n"
		}
		if g := strings.Join(got, "\n") + "\n"; g != want {
			t.Errorf("%s: got\n%swant\n%s", setRole, g, want)
		}
		if wantViews := map[string]int{"RESET ROLE": 1}[setRole]; matviews < wantViews || wantViews == 0 && matviews > 0 {
			t.Errorf("%s: %d materialized views", setRole, matviews)
		}
	}
}
