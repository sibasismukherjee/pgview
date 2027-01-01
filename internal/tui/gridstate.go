package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rivo/tview"

	"github.com/sibasismukherjee/pgview/internal/db"
)

// maxSortLevels limits how many columns the data view sorts by.
const maxSortLevels = 3

// columnSort is one level of the sort order.
type columnSort struct {
	col  string
	desc bool
}

func (s columnSort) direction() string {
	if s.desc {
		return "DESC"
	}
	return "ASC"
}

// Operators of the filter builder.
const (
	opLike      = "LIKE"
	opIsNull    = "IS NULL"
	opIsNotNull = "IS NOT NULL"
)

var filterOps = []string{"=", "!=", opLike, ">", "<", ">=", "<=", opIsNull, opIsNotNull}

func opTakesValue(op string) bool { return op != opIsNull && op != opIsNotNull }

// columnFilter is one condition added with the filter builder.
type columnFilter struct {
	col, op, val string
	oid          uint32
}

// String returns the condition as shown to the user.
func (f columnFilter) String() string {
	if !opTakesValue(f.op) {
		return f.col + " " + f.op
	}
	return f.col + " " + f.op + " " + sqlLiteral(f.val)
}

// sql returns the condition for a WHERE clause. Unlike the "/" filter, = and !=
// compare the value itself and not its text, so that an index can be used. !=
// also finds rows without a value.
func (f columnFilter) sql() string {
	col, lit := pgIdent(f.col), sqlLiteral(f.val)
	switch f.op {
	case opIsNull, opIsNotNull:
		return col + " " + f.op
	case "=", "!=":
		var cond string
		switch {
		case isArrayOID(f.oid):
			cond = lit + " = ANY(" + col + ")"
		case f.oid == oidJSONB || f.oid == oidJSON:
			cond = fmt.Sprintf("(%s::jsonb @> jsonb_build_array(%s::text) OR %s::text = %s)", col, lit, col, lit)
		default:
			if f.op == "!=" {
				return col + " IS DISTINCT FROM " + lit
			}
			return col + " = " + lit
		}
		if f.op == "!=" {
			return "(" + cond + ") IS NOT TRUE"
		}
		return cond
	case opLike:
		if !strings.Contains(f.val, "%") {
			lit = sqlLiteralLike(f.val)
		}
		if isArrayOID(f.oid) {
			return fmt.Sprintf("EXISTS (SELECT 1 FROM unnest(%s) _t WHERE _t::text ILIKE %s)", col, lit)
		}
		return col + "::text ILIKE " + lit
	}
	return col + " " + f.op + " " + lit
}

// gridState is what the user has chosen to see of a table.
type gridState struct {
	filter  string // text of the "/" filter
	filters []columnFilter
	sorts   []columnSort
	offset  int
}

// where returns all conditions for a WHERE clause, or "". The error says what is
// wrong with the "/" filter.
func (g gridState) where(columns []columnInfo) (string, error) {
	var conds []string
	c, err := parseFilter(g.filter, columns)
	if err != nil {
		return "", err
	}
	if c != "" {
		conds = append(conds, c)
	}
	for _, f := range g.filters {
		conds = append(conds, f.sql())
	}
	return strings.Join(conds, " AND "), nil
}

// orderBy returns the sort order for an ORDER BY clause, or "". The primary key
// always comes last, because rows with equal values have no fixed order: each
// page is a query of its own, and could repeat or skip them.
func (g gridState) orderBy(t db.Table) string {
	keys := make([]string, len(g.sorts))
	for i, s := range g.sorts {
		keys[i] = pgIdent(s.col) + " " + s.direction()
	}
	for _, col := range t.PK {
		if g.sortMark(col) == "" {
			keys = append(keys, pgIdent(col))
		}
	}
	if len(g.sorts) > 0 && len(t.PK) == 0 && hasRowID(t) {
		keys = append(keys, "tableoid", "ctid")
	}
	return strings.Join(keys, ", ")
}

// hasRowID reports whether the rows have a physical position (ctid), as opposed
// to those of a view or foreign table.
func hasRowID(t db.Table) bool { return t.Kind == "r" || t.Kind == "p" || t.Kind == "m" }

// stableOrder reports whether every row appears once while paging. Without a
// primary key and without sorting it is not enforced: sorting a whole table by
// position only to show its first page would be slow.
func (g gridState) stableOrder(t db.Table) bool {
	return len(t.PK) > 0 || len(g.sorts) > 0 && hasRowID(t)
}

// sortedBy returns the sort order as shown to the user, or "".
func (g gridState) sortedBy() string {
	keys := make([]string, len(g.sorts))
	for i, s := range g.sorts {
		keys[i] = s.col + " " + s.direction()
	}
	return strings.Join(keys, ", ")
}

// sortMark returns the arrow and rank shown in the header of col, or "".
func (g gridState) sortMark(col string) string {
	for i, s := range g.sorts {
		if s.col != col {
			continue
		}
		arrow := "↑"
		if s.desc {
			arrow = "↓"
		}
		return fmt.Sprintf(" %s%d", arrow, i+1)
	}
	return ""
}

// cycleSort moves col to its next state: ascending, descending, not sorted.
// With add, the other levels stay; otherwise col becomes the only one. ok is
// false when there are already maxSortLevels.
func cycleSort(sorts []columnSort, col string, add bool) (next []columnSort, ok bool) {
	i := slices.IndexFunc(sorts, func(s columnSort) bool { return s.col == col })
	if !add {
		switch {
		case i < 0:
			return []columnSort{{col: col}}, true
		case !sorts[i].desc:
			return []columnSort{{col: col, desc: true}}, true
		}
		return nil, true
	}
	next = slices.Clone(sorts)
	switch {
	case i < 0 && len(sorts) >= maxSortLevels:
		return sorts, false
	case i < 0:
		return append(next, columnSort{col: col}), true
	case !next[i].desc:
		next[i].desc = true
		return next, true
	}
	return slices.Delete(next, i, i+1), true
}

// filterChips returns the markup for the line above the data grid, or "".
func filterChips(filters []columnFilter) string {
	chips := make([]string, len(filters))
	for i, f := range filters {
		chips[i] = "[#9cdcfe]" + tview.Escape("["+f.String()+"]") + "[-]"
	}
	return strings.Join(chips, " ")
}
