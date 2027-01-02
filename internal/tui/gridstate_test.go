package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/config"
	"github.com/sibasismukherjee/pgview/internal/db"
)

func mustWhere(t *testing.T, g gridState, columns []columnInfo) string {
	t.Helper()
	where, err := g.where(columns)
	if err != nil {
		t.Fatal(err)
	}
	return where
}

func TestColumnFilterSQL(t *testing.T) {
	for _, tc := range []struct {
		f         columnFilter
		sql, chip string
	}{
		{columnFilter{col: "a", op: "=", val: "it's"}, `"a" = 'it''s'`, `a = 'it''s'`},
		{columnFilter{col: `we"ird`, op: "!=", val: "1"}, `"we""ird" IS DISTINCT FROM '1'`, `we"ird != '1'`},
		{columnFilter{col: "a", op: ">=", val: "5"}, `"a" >= '5'`, `a >= '5'`},
		{columnFilter{col: "a", op: opIsNull, val: "ignored"}, `"a" IS NULL`, `a IS NULL`},
		{columnFilter{col: "a", op: opIsNotNull}, `"a" IS NOT NULL`, `a IS NOT NULL`},
		{columnFilter{col: "a", op: opLike, val: "x_y"}, `"a"::text ILIKE '%x\_y%'`, `a LIKE 'x_y'`},
		{columnFilter{col: "a", op: opLike, val: "x%"}, `"a"::text ILIKE 'x%'`, `a LIKE 'x%'`},
		{columnFilter{col: "a", op: "!=", val: "x", oid: 1009}, `('x' = ANY("a")) IS NOT TRUE`, `a != 'x'`},
	} {
		if got := tc.f.sql(); got != tc.sql {
			t.Errorf("sql = %s, want %s", got, tc.sql)
		}
		if got := tc.f.String(); got != tc.chip {
			t.Errorf("chip = %s, want %s", got, tc.chip)
		}
	}
}

func TestGridStateClauses(t *testing.T) {
	var g gridState
	if mustWhere(t, g, nil) != "" || g.orderBy(db.Table{Kind: "r"}) != "" || g.sortedBy() != "" {
		t.Error("an empty state must have no clauses")
	}
	g = gridState{
		filter:  "a>1",
		filters: []columnFilter{{col: "b", op: opIsNull}, {col: "c", op: "=", val: "x"}},
		sorts:   []columnSort{{col: "b"}, {col: "C", desc: true}},
	}
	if got := mustWhere(t, g, []columnInfo{{Name: "a"}}); !strings.HasSuffix(got, ` AND "b" IS NULL AND "c" = 'x'`) || !strings.HasPrefix(got, `"a"`) {
		t.Errorf("where = %s", got)
	}
	// The primary key comes last, so that every row has one place.
	for _, tc := range []struct {
		table  db.Table
		want   string
		stable bool
	}{
		{db.Table{Kind: "r", PK: []string{"id", "b"}}, `"b" ASC, "C" DESC, "id"`, true},
		{db.Table{Kind: "r"}, `"b" ASC, "C" DESC, tableoid, ctid`, true},
		{db.Table{Kind: "v"}, `"b" ASC, "C" DESC`, false},
	} {
		if got := g.orderBy(tc.table); got != tc.want || g.stableOrder(tc.table) != tc.stable {
			t.Errorf("orderBy(%+v) = %s", tc.table, got)
		}
	}
	if (gridState{}).stableOrder(db.Table{Kind: "r"}) || (gridState{}).orderBy(db.Table{PK: []string{"id"}}) != `"id"` {
		t.Error("order without sorting")
	}
	if got := g.sortedBy(); got != "b ASC, C DESC" {
		t.Errorf("sortedBy = %s", got)
	}
	if g.sortMark("b") != " ↑1" || g.sortMark("C") != " ↓2" || g.sortMark("a") != "" {
		t.Errorf("marks: %q %q %q", g.sortMark("b"), g.sortMark("C"), g.sortMark("a"))
	}
}

// Free text is OR-ed across the columns, which must not swallow later filters.
func TestGridStateWhere_FreeTextIsGrouped(t *testing.T) {
	g := gridState{filter: "foo", filters: []columnFilter{{col: "a", op: opIsNull}}}
	got := mustWhere(t, g, []columnInfo{{Name: "a"}, {Name: "b"}})
	if !strings.HasPrefix(got, "(") || !strings.HasSuffix(got, `) AND "a" IS NULL`) {
		t.Errorf("where = %s", got)
	}
}

func TestCycleSort(t *testing.T) {
	a, aDesc := columnSort{col: "a"}, columnSort{col: "a", desc: true}
	b, c := columnSort{col: "b"}, columnSort{col: "c"}
	for _, tc := range []struct {
		name string
		in   []columnSort
		col  string
		add  bool
		want []columnSort
		ok   bool
	}{
		{"first", nil, "a", false, []columnSort{a}, true},
		{"descending", []columnSort{a}, "a", false, []columnSort{aDesc}, true},
		{"off", []columnSort{aDesc}, "a", false, nil, true},
		{"replaces the others", []columnSort{b, c}, "a", false, []columnSort{a}, true},
		{"adds", []columnSort{b}, "a", true, []columnSort{b, a}, true},
		{"toggles in place", []columnSort{a, b}, "a", true, []columnSort{aDesc, b}, true},
		{"removes one", []columnSort{aDesc, b}, "a", true, []columnSort{b}, true},
		{"at most three", []columnSort{a, b, c}, "d", true, []columnSort{a, b, c}, false},
	} {
		in := slices.Clone(tc.in)
		got, ok := cycleSort(tc.in, tc.col, tc.add)
		if !slices.Equal(got, tc.want) || ok != tc.ok {
			t.Errorf("%s: got %v, %v", tc.name, got, ok)
		}
		if !slices.Equal(tc.in, in) {
			t.Errorf("%s: the input was changed", tc.name)
		}
	}
}

func TestSearchBookmarks(t *testing.T) {
	all := []config.Bookmark{{Name: "slow orders"}, {Name: "[red] Orders"}, {Name: "users"}}
	names := func(q string) (out []string) {
		for _, m := range searchBookmarks(all, q) {
			out = append(out, m.Name)
		}
		return out
	}
	if got := names(""); !slices.Equal(got, []string{"slow orders", "[red] Orders", "users"}) {
		t.Errorf("all = %q", got)
	}
	if got := names("ORDERS"); !slices.Equal(got, []string{"slow orders", "[red] Orders"}) {
		t.Errorf("orders = %q", got)
	}
	if got := names("zzz"); len(got) != 0 {
		t.Errorf("zzz = %q", got)
	}
	for _, q := range []string{"", "ord", "é"} {
		name := "[red] Ordérs"
		_, pos := fuzzyScore(q, name)
		view := tview.NewTextView().SetDynamicColors(true).SetText(highlightMatch(name, pos))
		if got := strings.TrimSpace(view.GetText(true)); got != name {
			t.Errorf("highlight %q shows %q", q, got)
		}
	}
}

// The hints get half of the window, so 60 characters fit a 120-column window.
func TestHotkeysFit(t *testing.T) {
	for name, hints := range map[string]string{
		"data": hotkeysData, "sql": hotkeysSQL, "filter": hotkeysFilterBar, "plan": hotkeysPlan, "bookmarks": hotkeysBookmarks, "tables": hotkeysTableList, "help": hotkeysHelp,
	} {
		lines := strings.Split(hints, "\n")
		if len(lines) > 5 {
			t.Errorf("%s: %d lines do not fit the header", name, len(lines))
		}
		for _, line := range lines {
			if w := tview.TaggedStringWidth(line); w > 60 {
				t.Errorf("%s: %d columns: %s", name, w, line)
			}
		}
	}
}
