package tui

import (
	"strings"
	"testing"
)

// ── topCompletion ─────────────────────────────────────────────────────────────

func TestTopCompletion_KeywordMatch(t *testing.T) {
	got := topCompletion("sel", nil)
	if got != "SELECT" {
		t.Errorf("topCompletion(%q) = %q, want %q", "sel", got, "SELECT")
	}
}

func TestTopCompletion_CaseInsensitive(t *testing.T) {
	lower := topCompletion("sel", nil)
	upper := topCompletion("SEL", nil)
	if lower != upper {
		t.Errorf("case mismatch: %q vs %q", lower, upper)
	}
}

func TestTopCompletion_ReturnsEmptyOnFullMatch(t *testing.T) {
	// If the user already typed the full keyword, don't suggest itself.
	got := topCompletion("SELECT", nil)
	if got != "" {
		t.Errorf("topCompletion(exact match) = %q, want empty", got)
	}
}

func TestTopCompletion_EmptyPrefixReturnsEmpty(t *testing.T) {
	got := topCompletion("", nil)
	if got != "" {
		t.Errorf("topCompletion(%q) = %q, want empty", "", got)
	}
}

func TestTopCompletion_NoMatch(t *testing.T) {
	got := topCompletion("zzzzzz", nil)
	if got != "" {
		t.Errorf("topCompletion(no match) = %q, want empty", got)
	}
}

func TestTopCompletion_FrequencyOrder(t *testing.T) {
	// "SELECT" should beat "SET" for prefix "S" because SELECT comes first
	// in the keyword list by design.
	got := topCompletion("s", nil)
	if got != "SELECT" {
		t.Errorf("topCompletion(%q) = %q, want %q (frequency order)", "s", got, "SELECT")
	}
}

func TestTopCompletion_TableNameFallback(t *testing.T) {
	// "use" has no keyword match but matches table name "users".
	got := topCompletion("use", []string{"users", "products"})
	if got != "users" {
		t.Errorf("topCompletion(table fallback) = %q, want %q", got, "users")
	}
}

func TestTopCompletion_KeywordBeforeTable(t *testing.T) {
	// "sel" matches keyword "SELECT" which should win over a table named "selects".
	got := topCompletion("sel", []string{"selects"})
	if got != "SELECT" {
		t.Errorf("topCompletion(keyword beats table) = %q, want %q", got, "SELECT")
	}
}

// ── wordAtCursor ──────────────────────────────────────────────────────────────

func TestWordAtCursor_EndOfWord(t *testing.T) {
	text := "SELECT * FROM use"
	word, start := wordAtCursor(text, len(text))
	if word != "use" || start != 14 {
		t.Errorf("wordAtCursor end-of-word: got (%q, %d), want (%q, %d)", word, start, "use", 14)
	}
}

func TestWordAtCursor_AfterSpace(t *testing.T) {
	text := "SELECT "
	word, start := wordAtCursor(text, len(text))
	if word != "" || start != len(text) {
		t.Errorf("wordAtCursor after space: got (%q, %d), want (%q, %d)", word, start, "", len(text))
	}
}

func TestWordAtCursor_EmptyText(t *testing.T) {
	word, start := wordAtCursor("", 0)
	if word != "" || start != 0 {
		t.Errorf("wordAtCursor empty: got (%q, %d)", word, start)
	}
}

func TestWordAtCursor_MidWord(t *testing.T) {
	text := "SELEC"
	word, start := wordAtCursor(text, 3) // cursor after "SEL"
	if word != "SEL" || start != 0 {
		t.Errorf("wordAtCursor mid-word: got (%q, %d), want (%q, %d)", word, start, "SEL", 0)
	}
}

// A quoted name is one word, also before its closing quote is typed.
func TestWordAtCursor_Quoted(t *testing.T) {
	for text, want := range map[string]string{
		`SELECT "Full N`:   `"Full N`,
		`SELECT "Full N"`:  `"Full N"`,
		`SELECT "Full N" `: "",
		"SELECT naï":       "naï",
	} {
		if word, start := wordAtCursor(text, len(text)); word != want || text[start:] != want {
			t.Errorf("wordAtCursor(%s) = %q, %d; want %q", text, word, start, want)
		}
	}
}

func TestSQLName(t *testing.T) {
	for name, want := range map[string]string{"id": "id", "a_1$": "a_1$", "Status": `"Status"`, "full name": `"full name"`, "order": `"order"`, "1a": `"1a"`, "naïve": `"naïve"`} {
		if got := sqlName(name); got != want {
			t.Errorf("sqlName(%s) = %s, want %s", name, got, want)
		}
	}
}

// ── sqlKeywords ───────────────────────────────────────────────────────────────

func TestSQLKeywords_ContainsEssential(t *testing.T) {
	essential := []string{"SELECT", "FROM", "WHERE", "JOIN", "ORDER BY", "GROUP BY", "LIMIT"}
	kwSet := make(map[string]struct{}, len(sqlKeywords))
	for _, kw := range sqlKeywords {
		kwSet[kw] = struct{}{}
	}
	for _, kw := range essential {
		if _, ok := kwSet[kw]; !ok {
			t.Errorf("sqlKeywords missing %q", kw)
		}
	}
}

func TestSQLKeywords_SelectFirst(t *testing.T) {
	// SELECT must be the first keyword (highest-frequency position).
	if len(sqlKeywords) == 0 || sqlKeywords[0] != "SELECT" {
		t.Errorf("sqlKeywords[0] = %q, want %q", sqlKeywords[0], "SELECT")
	}
}

func TestSQLKeywords_NoDuplicates(t *testing.T) {
	seen := make(map[string]int)
	for _, kw := range sqlKeywords {
		seen[kw]++
	}
	for kw, count := range seen {
		if count > 1 {
			t.Errorf("duplicate keyword %q", kw)
		}
	}
}

func TestSQLKeywords_AllUppercase(t *testing.T) {
	for _, kw := range sqlKeywords {
		if strings.ToUpper(kw) != kw {
			t.Errorf("keyword %q is not all uppercase", kw)
		}
	}
}
