package tui

import (
	"strings"
	"testing"

	"github.com/sibasismukherjee/pgview/internal/db"
)

func TestBuildRowUpdate(t *testing.T) {
	fields := []rowField{
		{col: "order_id", origVal: "1", newVal: "1"},
		{col: "Pos", origVal: "it's", newVal: "2", modified: true},
		{col: "qty", origVal: "10", newVal: db.Null, modified: true},
		{col: "gone", origVal: db.Null, newVal: "1", modified: true},
		{col: "done", origVal: "true", newVal: "false", oid: oidBool, modified: true},
		{col: "note", origVal: "x", newVal: "NULL", modified: true}, // the text
	}
	got, err := buildRowUpdate("public", `Line "Items"`, fields, []string{"order_id", "Pos"})
	want := `UPDATE "public"."Line ""Items""" SET "Pos" = '2', "qty" = NULL, "gone" = '1', "done" = 'false', "note" = 'NULL' WHERE "order_id" = '1' AND "Pos" = 'it''s'` +
		` AND "qty" IS NOT NULL AND format('%s', "qty") COLLATE "C" = '10' AND "gone" IS NULL AND "done" = true` +
		` AND "note" IS NOT NULL AND format('%s', "note") COLLATE "C" = 'x'`
	if err != nil || got != want {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
	for _, pk := range [][]string{nil, {"order_id", "missing"}} {
		if got, err := buildRowUpdate("public", "t", fields, pk); err == nil {
			t.Errorf("primary key %v: got %s, want an error", pk, got)
		}
	}
}

func TestAdoptRow(t *testing.T) {
	fields := func() []rowField {
		return []rowField{
			{col: "id", origVal: "1", newVal: "1"},
			{col: "a", origVal: "old", newVal: "mine", modified: true},
			{col: "b", origVal: "b", newVal: "b"},
		}
	}
	for name, tc := range map[string]struct {
		current map[string]string
		want    string
	}{
		"unknown": {nil, ""},
		"gone":    {map[string]string{}, "does not exist"},
		"same":    {map[string]string{"id": "1", "a": "old", "b": "b"}, ""},
		"changed": {map[string]string{"id": "1", "a": "theirs", "b": "b2"}, `a is now "theirs"`},
		"null":    {map[string]string{"id": "1", "a": db.Null, "b": "b"}, "a is now NULL"},
	} {
		f := fields()
		got := adoptRow(f, tc.current)
		if (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		if f[1].newVal != "mine" || !f[1].modified {
			t.Errorf("%s: the edit is lost: %+v", name, f[1])
		}
		if name == "changed" && (f[1].origVal != "theirs" || f[2].newVal != "b2" || f[2].modified) {
			t.Errorf("fields = %+v", f)
		}
	}
}
