package tui

import (
	"strings"
	"testing"
)

var testCols = []columnInfo{
	{Name: "id"},
	{Name: "name"},
	{Name: "tags"},
	{Name: "status"},
	{Name: "created_at"},
	{Name: "score"},
}

var testColsTyped = []columnInfo{
	{Name: "id"},
	{Name: "name"},
	{Name: "tags", OID: 1009}, // text[]
	{Name: "meta", OID: 3802}, // jsonb
	{Name: "score"},
}

func mustParse(t *testing.T, input string, columns []columnInfo) string {
	t.Helper()
	where, err := parseFilter(input, columns)
	if err != nil {
		t.Fatalf("parseFilter(%q): %v", input, err)
	}
	return where
}

func TestParseFilterEmpty(t *testing.T) {
	if got := mustParse(t, "", testCols); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
	if got := mustParse(t, "   ", testCols); got != "" {
		t.Errorf("expected empty for whitespace, got %q", got)
	}
}

func TestParseFilterEquals(t *testing.T) {
	// Exact match — no wildcards added automatically.
	got := mustParse(t, "tags=ae", testCols)
	want := `"tags"::text ILIKE 'ae'`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseFilterEqualsSubstring(t *testing.T) {
	// User supplies wildcards explicitly for substring match.
	got := mustParse(t, "tags=%ae%", testCols)
	want := `"tags"::text ILIKE '%ae%'`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseFilterNotEquals(t *testing.T) {
	got := mustParse(t, "status!=active", testCols)
	want := `("status"::text ILIKE 'active') IS NOT TRUE`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseFilterGreaterThan(t *testing.T) {
	got := mustParse(t, "score>100", testCols)
	want := `"score" > '100'`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseFilterLessThanOrEqual(t *testing.T) {
	got := mustParse(t, "score<=50", testCols)
	want := `"score" <= '50'`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseFilterFreeText(t *testing.T) {
	got := mustParse(t, "hello", testCols)
	// should produce an OR across all columns
	if !strings.Contains(got, "ILIKE '%hello%'") {
		t.Errorf("free text should produce ILIKE, got %q", got)
	}
	if !strings.Contains(got, `"tags"`) {
		t.Errorf("free text should include tags column, got %q", got)
	}
}

func TestParseFilterMultipleTerms(t *testing.T) {
	got := mustParse(t, "tags=ae status=active", testCols)
	if !strings.Contains(got, " AND ") {
		t.Errorf("multiple terms should be AND-ed, got %q", got)
	}
	if !strings.Contains(got, `"tags"::text ILIKE 'ae'`) {
		t.Errorf("first term missing, got %q", got)
	}
	if !strings.Contains(got, `"status"::text ILIKE 'active'`) {
		t.Errorf("second term missing, got %q", got)
	}
}

func TestParseFilterSQLInjection(t *testing.T) {
	// Single quotes in value must be escaped
	got := mustParse(t, "name=O'Brien", testCols)
	if strings.Contains(got, "O'Brien") {
		t.Errorf("unescaped single quote in output: %q", got)
	}
	if !strings.Contains(got, "O''Brien") {
		t.Errorf("expected doubled single quote, got %q", got)
	}
}

func TestParseFilterQuotedValue(t *testing.T) {
	got := mustParse(t, `name="john doe"`, testCols)
	want := `"name"::text ILIKE 'john doe'`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseFilterWildcards(t *testing.T) {
	// Only % is a wildcard.
	tests := []struct {
		input string
		want  string
	}{
		// substring: both sides
		{"tags=%eg%", `"tags"::text ILIKE '%eg%'`},
		// prefix only
		{"tags=eg%", `"tags"::text ILIKE 'eg%'`},
		// suffix only
		{"tags=%eg", `"tags"::text ILIKE '%eg'`},
		// trailing digit+wildcard
		{"name=100%", `"name"::text ILIKE '100%'`},
		// an underscore and a backslash stand for themselves
		{"name=jo_n", `"name"::text ILIKE 'jo\_n'`},
		{`name=a\b`, `"name"::text ILIKE 'a\\b'`},
		// exact — no wildcards at all
		{"tags=eg", `"tags"::text ILIKE 'eg'`},
	}
	for _, tt := range tests {
		got := mustParse(t, tt.input, testCols)
		if got != tt.want {
			t.Errorf("parseFilter(%q): got %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestSQLLiteral(t *testing.T) {
	got := sqlLiteral("O'Brien")
	want := "'O''Brien'"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSQLLiteralLike(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"hello", "'%hello%'"},
		{"O'Brien", "'%O''Brien%'"},
		{"100%", `'%100\%%'`},
		{"user_name", `'%user\_name%'`},
	}
	for _, tt := range tests {
		got := sqlLiteralLike(tt.in)
		if got != tt.want {
			t.Errorf("sqlLiteralLike(%q): got %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseFilterNoColumns(t *testing.T) {
	// With no known columns, free text returns ""
	got := mustParse(t, "hello", nil)
	if got != "" {
		t.Errorf("no columns: expected empty, got %q", got)
	}
}

func TestParseFilterNames(t *testing.T) {
	cols := []columnInfo{{Name: "Full Name"}, {Name: "id"}, {Name: "ID"}, {Name: `a"b`}, {Name: "x.y"}}
	for input, want := range map[string]string{
		`"Full Name"=x`:     `"Full Name"::text ILIKE 'x'`,
		`"full name"="a b"`: `"Full Name"::text ILIKE 'a b'`, // case does not matter
		"ID=1":              `"ID"::text ILIKE '1'`,          // but an exact name wins
		"id=1":              `"id"::text ILIKE '1'`,
		"Id=1":              `"id"::text ILIKE '1'`,
		`"a""b">1`:          `"a""b" > '1'`,
		"x.y<>1":            `("x.y"::text ILIKE '1') IS NOT TRUE`,
		"id=":               `"id"::text ILIKE ''`,
		"id=a=b":            `"id"::text ILIKE 'a=b'`,
	} {
		if got := mustParse(t, input, cols); got != want {
			t.Errorf("%s: got %s, want %s", input, got, want)
		}
	}
	if got := mustParse(t, `"a=b"`, []columnInfo{{Name: "id"}}); !strings.Contains(got, "'%a=b%'") {
		t.Errorf("text in quotes must be searched for, got %s", got)
	}
}

// A filter that cannot be read must not look like one without results.
func TestParseFilterErrors(t *testing.T) {
	for input, want := range map[string]string{
		"bogus=val":      "no column bogus",
		`"no such"=val`:  "no column no such",
		"=x":             "cannot read",
		"name = x":       "cannot read",
		`name="open`:     "not closed",
		"name=a other=b": "no column other",
	} {
		if got, err := parseFilter(input, testCols); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %q, %v; want %q", input, got, err, want)
		}
	}
}

func TestParseFilterTypedColumns(t *testing.T) {
	const element = `EXISTS (SELECT 1 FROM unnest("tags") _t WHERE _t::text ILIKE 'eg')`
	for input, want := range map[string]string{
		"tags=eg":    element,
		"tags!=eg":   "(" + element + ") IS NOT TRUE",
		"name=alice": `"name"::text ILIKE 'alice'`,
	} {
		if got := mustParse(t, input, testColsTyped); got != want {
			t.Errorf("%s: got %s, want %s", input, got, want)
		}
	}
	if got := mustParse(t, "meta=foo", testColsTyped); !strings.Contains(got, "jsonb_typeof") || !strings.Contains(got, "#>> '{}' ILIKE 'foo'") {
		t.Errorf("jsonb: got %s", got)
	}
}
