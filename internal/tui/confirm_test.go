package tui

import "testing"

func TestParsePlanRows(t *testing.T) {
	for explain, want := range map[string]int64{
		`[{"Plan": {"Node Type": "ModifyTable", "Plan Rows": 0, "Plans": [{"Node Type": "Seq Scan", "Plan Rows": 120}]}}]`: 120,
		// Partitions before PostgreSQL 14, and a subquery that is not an input.
		`[{"Plan": {"Node Type": "ModifyTable", "Plan Rows": 9, "Plans": [
			{"Plan Rows": 500, "Parent Relationship": "InitPlan"},
			{"Plan Rows": 4, "Parent Relationship": "Member"}, {"Plan Rows": 5, "Parent Relationship": "Member"}]}}]`: 9,
		`[{"Plan": {"Node Type": "Seq Scan", "Plan Rows": 7}}]`: 7,
		`[{"Plan": {"Node Type": "ModifyTable"}}]`:              -1,
		"[]":    -1,
		"map[]": -1,
	} {
		if got := parsePlanRows(explain); got != want {
			t.Errorf("parsePlanRows(%s) = %d, want %d", explain, got, want)
		}
	}
}
