package tui

import "testing"

func TestBuildRowUpdate(t *testing.T) {
	fields := []rowField{
		{col: "order_id", origVal: "1", newVal: "1"},
		{col: "Pos", origVal: "it's", newVal: "2", modified: true},
		{col: "qty", origVal: "10", newVal: "null", modified: true},
	}
	got, err := buildRowUpdate("public", `Line "Items"`, fields, []string{"order_id", "Pos"})
	want := `UPDATE "public"."Line ""Items""" SET "Pos" = '2', "qty" = NULL WHERE "order_id" = '1' AND "Pos" = 'it''s'`
	if err != nil || got != want {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
	for _, pk := range [][]string{nil, {"order_id", "missing"}} {
		if got, err := buildRowUpdate("public", "t", fields, pk); err == nil {
			t.Errorf("primary key %v: got %s, want an error", pk, got)
		}
	}
}
