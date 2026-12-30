package tui

import "testing"

func TestDmlStmtType(t *testing.T) {
	tests := []struct {
		sql  string
		want string
	}{
		{"SELECT * FROM t", ""},
		{"select * from t", ""},
		{"UPDATE t SET x=1", "UPDATE"},
		{"update t set x=1 where id=1", "UPDATE"},
		{"DELETE FROM t WHERE id=1", "DELETE"},
		{"INSERT INTO t (a) VALUES (1)", "INSERT"},
		{"TRUNCATE TABLE t", "TRUNCATE"},
		{"-- comment\nUPDATE t SET x=1", "UPDATE"},
		{"-- only comment", ""},
		{"", ""},
	}
	for _, tc := range tests {
		if got := dmlStmtType(tc.sql); got != tc.want {
			t.Errorf("dmlStmtType(%q) = %q, want %q", tc.sql, got, tc.want)
		}
	}
}

func TestHasWhereClause(t *testing.T) {
	tests := []struct {
		sql  string
		want bool
	}{
		{"UPDATE t SET x=1 WHERE id=1", true},
		{"DELETE FROM t WHERE id=1", true},
		{"UPDATE t SET x=1", false},
		{"DELETE FROM t", false},
		{"SELECT * FROM t WHERE x=1", true},
		{"DELETE FROM t", false},
	}
	for _, tc := range tests {
		if got := hasWhereClause(tc.sql); got != tc.want {
			t.Errorf("hasWhereClause(%q) = %v, want %v", tc.sql, got, tc.want)
		}
	}
}
