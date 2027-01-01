package tui

import (
	"strings"
	"testing"
)

// ── sqlBarText ────────────────────────────────────────────────────────────────

func TestSQLBarText_SingleLine(t *testing.T) {
	out := sqlBarText("SELECT * FROM foo")
	plain := stripTviewTags(out)

	if !strings.Contains(plain, "▸") {
		t.Errorf("expected ▸ leader, got: %q", plain)
	}
	if !strings.Contains(plain, "SELECT * FROM foo") {
		t.Errorf("expected SQL text, got: %q", plain)
	}
	if !strings.HasPrefix(out, "\n") {
		t.Errorf("expected leading newline for top padding, got: %q", out)
	}
}

func TestSQLBarText_MultiLine(t *testing.T) {
	sql := "SELECT *\nFROM foo\nWHERE id = 1"
	out := sqlBarText(sql)
	plain := stripTviewTags(out)

	lines := strings.Split(strings.TrimLeft(plain, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 content lines, got %d: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], "▸") {
		t.Errorf("first line should contain ▸, got: %q", lines[0])
	}
	if !strings.Contains(lines[0], "SELECT *") {
		t.Errorf("first line should contain SELECT *, got: %q", lines[0])
	}
	if !strings.Contains(lines[1], "FROM foo") {
		t.Errorf("second line should contain FROM foo, got: %q", lines[1])
	}
	if !strings.Contains(lines[2], "WHERE id = 1") {
		t.Errorf("third line should contain WHERE clause, got: %q", lines[2])
	}
	// Subsequent lines must not carry the ▸ leader.
	if strings.Contains(lines[1], "▸") {
		t.Errorf("second line should NOT contain ▸, got: %q", lines[1])
	}
}

func TestSQLBarText_TviewEscape(t *testing.T) {
	// SQL containing a ']' must be escaped so tview doesn't mis-parse it as a
	// closing color tag.  tview.Escape replaces ']' with '[]', so a literal
	// '[active]' becomes '[active[]' in the raw markup string.
	sql := `SELECT * FROM users WHERE tag = '[active]'`
	out := sqlBarText(sql)

	// The escape sequence for ']' is '[]'; verify it appears in the raw output.
	if !strings.Contains(out, "[]") {
		t.Errorf("expected tview-escaped bracket ([] ...) in raw output, got: %q", out)
	}
	// The word "active" must still be present (not silently consumed).
	if !strings.Contains(out, "active") {
		t.Errorf("expected 'active' text to survive escaping, got: %q", out)
	}
}

func TestSQLBarText_LeadingTrailingWhitespace(t *testing.T) {
	sql := "  \n  SELECT 1  \n  "
	out := sqlBarText(sql)
	plain := stripTviewTags(out)

	if !strings.Contains(plain, "SELECT 1") {
		t.Errorf("expected trimmed SQL text, got: %q", plain)
	}
}

// ── sqlBarHeight ──────────────────────────────────────────────────────────────

func TestSQLBarHeight(t *testing.T) {
	tests := []struct {
		name string
		sql  string
		want int
	}{
		{"single line", "SELECT 1", 2},
		{"two lines", "SELECT *\nFROM foo", 3},
		{"three lines", "SELECT *\nFROM foo\nWHERE id = 1", 4},
		{"four lines hits cap", "SELECT *\nFROM foo\nWHERE id = 1\nLIMIT 10", 5},
		{"five lines capped", "a\nb\nc\nd\ne", 5},
		{"ten lines capped", strings.Repeat("line\n", 9) + "line", 5},
		{"trailing whitespace trimmed", "SELECT 1\n", 2},
		{"leading+trailing whitespace", "  SELECT 1  ", 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sqlBarHeight(tc.sql)
			if got != tc.want {
				t.Errorf("sqlBarHeight(%q) = %d, want %d", tc.sql, got, tc.want)
			}
		})
	}
}

func TestSQLTemplates(t *testing.T) {
	sqlOf := func(cols []columnInfo, pk ...string) map[string]string {
		out := map[string]string{}
		for _, item := range buildSQLTemplates("s", "T", cols, pk) {
			out[strings.TrimSpace(item.label)] = strings.Join(strings.Fields(item.sql), " ")
		}
		return out
	}
	check := func(got map[string]string, want map[string]string) {
		t.Helper()
		for label, sql := range want {
			if got[label] != sql {
				t.Errorf("%s:\n got  %s\n want %s", label, got[label], sql)
			}
		}
	}
	// A key of two columns that the user has to fill in.
	check(sqlOf([]columnInfo{{Name: "a"}, {Name: "b"}, {Name: "Qty"}, {Name: "at", Default: true}}, "b", "a"), map[string]string{
		"SELECT WHERE": `SELECT * FROM "s"."T" WHERE "b" = AND "a" =`,
		"INSERT":       `INSERT INTO "s"."T" ("a", "b", "Qty", "at") VALUES ('', '', '', DEFAULT)`,
		"UPDATE":       `UPDATE "s"."T" SET "Qty" = '', "at" = '' WHERE "b" = AND "a" =`,
		"DELETE":       `DELETE FROM "s"."T" WHERE "b" = AND "a" =`,
		"UPSERT": `INSERT INTO "s"."T" ("a", "b", "Qty", "at") VALUES ('', '', '', DEFAULT) ON CONFLICT ("b", "a") ` +
			`DO UPDATE SET "Qty" = EXCLUDED."Qty", "at" = EXCLUDED."at"`,
	})
	// Columns that the database fills in.
	check(sqlOf([]columnInfo{
		{Name: "id", Default: true, FilledIn: true, Always: "IDENTITY"}, {Name: "name"}, {Name: "len", FilledIn: true, Always: "GENERATED"},
	}, "id"), map[string]string{
		"INSERT": `INSERT INTO "s"."T" ("name") VALUES ('')`,
		"UPDATE": `UPDATE "s"."T" SET "name" = '' WHERE "id" =`,
		"UPSERT": `INSERT INTO "s"."T" ("id", "name") OVERRIDING SYSTEM VALUE VALUES ('', '') ON CONFLICT ("id") DO UPDATE SET "name" = EXCLUDED."name"`,
	})
	check(sqlOf([]columnInfo{{Name: "id", FilledIn: true}}, "id"), map[string]string{"INSERT": `INSERT INTO "s"."T" DEFAULT VALUES`})
	// Without a primary key, the first column may match several rows.
	check(sqlOf([]columnInfo{{Name: "a"}, {Name: "b"}}), map[string]string{
		"DELETE": `-- no primary key: check which rows this matches DELETE FROM "s"."T" WHERE "a" =`,
		"UPSERT": `INSERT INTO "s"."T" ("a", "b") VALUES ('', '') ON CONFLICT DO NOTHING`,
	})
}

func TestSQLPreview(t *testing.T) {
	if got := sqlPreview("a\n  ééééé", 5); got != "a éé…" {
		t.Errorf("got %q", got)
	}
}
