package tui

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rivo/tview"
)

func TestExplainSQL(t *testing.T) {
	const plan, analyze = "EXPLAIN (FORMAT TEXT) ", "EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) "
	for _, tc := range []struct {
		query         string
		plan, analyze string // "" means refused
	}{
		{"SELECT ';' -- a; b\n, 2 -- c", plan + "SELECT ';' -- a; b\n, 2", analyze + "SELECT ';' -- a; b\n, 2"},
		{"SELECT 1; -- done", plan + "SELECT 1", analyze + "SELECT 1"},
		{"WITH x AS (SELECT 1) SELECT * FROM x", plan + "WITH x AS (SELECT 1) SELECT * FROM x", analyze + "WITH x AS (SELECT 1) SELECT * FROM x"},
		{"DELETE FROM t", plan + "DELETE FROM t", ""},
		{"/* x */ update t set a = 1", plan + "update t set a = 1", ""},
		{"INSERT INTO t VALUES (1)", plan + "INSERT INTO t VALUES (1)", ""},
		{"WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", plan + "WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", ""},
		{"CREATE TABLE u AS SELECT 1", plan + "CREATE TABLE u AS SELECT 1", ""},
		{"SELECT 1; DROP TABLE t", "", ""},
		{"EXPLAIN SELECT 1", "", ""},
		{" -- nothing", "", ""},
	} {
		for _, a := range []bool{false, true} {
			want := tc.plan
			if a {
				want = tc.analyze
			}
			got, err := explainSQL(tc.query, a)
			if got != want || (err == nil) != (want != "") {
				t.Errorf("explainSQL(%q, %v) = %q, %v; want %q", tc.query, a, got, err, want)
			}
		}
	}
}

func TestSlowSteps(t *testing.T) {
	lines := strings.Split(`Sort  (cost=1.00..2.00 rows=9 width=8) (actual time=101.000..102.000 rows=9 loops=1)
  Sort Key: a
  ->  Nested Loop  (cost=1.00..2.00 rows=9 width=8) (actual time=0.100..100.000 rows=9 loops=1)
        ->  Seq Scan on t  (cost=0.00..1.00 rows=9 width=8) (actual time=0.010..9.000 rows=9 loops=1)
        ->  Index Scan using u_pkey on u  (cost=0.00..1.00 rows=1 width=8) (actual time=0.010..8.000 rows=1 loops=10)
        ->  Seq Scan on v  (cost=0.00..1.00 rows=1 width=8) (never executed)
Execution Time: 102.1 ms`, "\n")
	// Only the index scan: 80 of 102 ms. Its parents merely include that time.
	if got := slices.Collect(maps.Keys(slowSteps(lines))); !slices.Equal(got, []int{4}) {
		t.Errorf("slow lines = %v, want [4]", got)
	}

	out := renderPlan(lines)
	for _, want := range []string{"[#dcdcaa::b]Sort[", "[#5aa03c::b]Index Scan using u_pkey on u[", "[#be6432::b]Seq Scan on t["} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "slow") != 1 {
		t.Errorf("want one slow mark:\n%s", out)
	}

	fast := []string{"Result  (cost=0.00..0.01 rows=1 width=4) (actual time=0.001..0.002 rows=1 loops=1)"}
	if len(slowSteps(fast)) != 0 {
		t.Error("a step of a few microseconds is not slow")
	}
}

func TestRenderPlan_KeepsText(t *testing.T) {
	lines := []string{"Seq Scan on t  (cost=0.00..1.00 rows=9 width=8)", "  Filter: (tags = '{[red]}'::text[])"}
	view := tview.NewTextView().SetDynamicColors(true).SetText(renderPlan(lines))
	want := " " + lines[0] + "\n " + lines[1]
	if got := strings.TrimRight(view.GetText(true), "\n"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
