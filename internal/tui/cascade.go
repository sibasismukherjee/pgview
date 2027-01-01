package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/db"
)

// A DELETE or UPDATE can change more rows than its own: foreign keys with ON
// DELETE or ON UPDATE CASCADE, SET NULL, or SET DEFAULT pass it on to other
// tables, and from there to further ones. This file finds those rows before the
// write runs, and brings the statements that restore all of them in an order
// in which the foreign keys hold.

// relation is a table that a write can change.
type relation struct {
	OID      string       `json:"oid"`
	Schema   string       `json:"schema"`
	Name     string       `json:"name"`
	Kind     string       `json:"kind"` // pg_class.relkind
	Columns  []relColumn  `json:"columns"`
	PK       []string     `json:"pk"`
	Refs     []foreignKey `json:"refs"` // foreign keys that point to this table
	Triggers []relTrigger `json:"triggers"`
}

type relColumn struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Identity  string `json:"identity"`  // a = ALWAYS, d = BY DEFAULT, or empty
	Generated string `json:"generated"` // not empty for a generated column
}

type foreignKey struct {
	Child    string   `json:"child"` // OID of the table that has the key
	Cols     []string `json:"cols"`  // columns of the child
	RefCols  []string `json:"ref_cols"`
	OnDelete string   `json:"on_delete"` // a, r, c = CASCADE, n = SET NULL, d = SET DEFAULT
	OnUpdate string   `json:"on_update"`
	// DeleteCols are the columns of ON DELETE SET NULL (columns); empty means all.
	DeleteCols []string `json:"delete_cols"`
}

type relTrigger struct {
	Name string `json:"name"`
	Type int    `json:"type"` // pg_trigger.tgtype
}

// Bits of pg_trigger.tgtype.
var triggerEvents = map[string]int{"INSERT": 4, "DELETE": 8, "UPDATE": 16}

func (r *relation) fq() string { return pgIdent(r.Schema) + "." + pgIdent(r.Name) }

// columnNames returns all columns, or only those that accept a value.
func (r *relation) columnNames(writable bool) []string {
	var cols []string
	for _, c := range r.Columns {
		if !writable || c.Generated == "" {
			cols = append(cols, c.Name)
		}
	}
	return cols
}

// overriding reports whether the table has a GENERATED ALWAYS identity column,
// which only accepts explicit values with OVERRIDING SYSTEM VALUE.
func (r *relation) overriding() bool {
	return slices.ContainsFunc(r.Columns, func(c relColumn) bool { return c.Identity == "a" })
}

func (r *relation) typeOf(col string) string {
	for _, c := range r.Columns {
		if c.Name == col {
			return c.Type
		}
	}
	return "text"
}

// loadRelation reads the definition of one table. oid is a SQL expression. The
// result is nil when there is no such table.
//
// Foreign keys and triggers can also belong to the partitioned table above or
// to a partition below. attidentity and some other columns do not exist on
// older servers, so they are read through jsonb.
func loadRelation(s *db.Session, oid string) (*relation, error) {
	r, err := s.Query(fmt.Sprintf(`
		WITH RECURSIVE
		up AS (
			SELECT c.oid FROM pg_class c WHERE c.oid = %s
			UNION SELECT i.inhparent FROM up JOIN pg_inherits i ON i.inhrelid = up.oid),
		down AS (
			SELECT c.oid FROM pg_class c WHERE c.oid = %[1]s
			UNION SELECT i.inhrelid FROM down JOIN pg_inherits i ON i.inhparent = down.oid),
		family AS (SELECT oid FROM up UNION SELECT oid FROM down)
		SELECT json_build_object(
			'oid', c.oid::text, 'schema', n.nspname, 'name', c.relname, 'kind', c.relkind,
			'columns', (
				SELECT json_agg(json_build_object(
					'name', a.attname, 'type', format_type(a.atttypid, a.atttypmod),
					'identity', COALESCE(to_jsonb(a)->>'attidentity', ''),
					'generated', COALESCE(to_jsonb(a)->>'attgenerated', '')) ORDER BY a.attnum)
				FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped),
			'pk', (
				SELECT json_agg(a.attname ORDER BY a.attnum)
				FROM pg_index i JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = ANY(i.indkey)
				WHERE i.indrelid = c.oid AND i.indisprimary),
			'refs', (
				SELECT json_agg(json_build_object(
					'child', f.conrelid::text, 'on_delete', f.confdeltype, 'on_update', f.confupdtype,
					'cols', (SELECT json_agg(a.attname ORDER BY k.pos)
						FROM unnest(f.conkey) WITH ORDINALITY k(num, pos)
						JOIN pg_attribute a ON a.attrelid = f.conrelid AND a.attnum = k.num),
					'ref_cols', (SELECT json_agg(a.attname ORDER BY k.pos)
						FROM unnest(f.confkey) WITH ORDINALITY k(num, pos)
						JOIN pg_attribute a ON a.attrelid = f.confrelid AND a.attnum = k.num),
					'delete_cols', (SELECT json_agg(a.attname)
						FROM jsonb_array_elements_text(CASE jsonb_typeof(to_jsonb(f)->'confdelsetcols')
							WHEN 'array' THEN to_jsonb(f)->'confdelsetcols' ELSE '[]' END) k(num)
						JOIN pg_attribute a ON a.attrelid = f.conrelid AND a.attnum = k.num::int)
					) ORDER BY f.conname, f.oid)
				FROM pg_constraint f
				WHERE f.contype = 'f' AND f.confrelid IN (SELECT oid FROM family)
					AND COALESCE(to_jsonb(f)->>'conparentid', '0') = '0'),
			'triggers', (
				SELECT json_agg(DISTINCT jsonb_build_object('name', t.tgname, 'type', t.tgtype))
				FROM pg_trigger t
				WHERE t.tgrelid IN (SELECT oid FROM down) AND NOT t.tgisinternal AND t.tgenabled IN ('O', 'A')))
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.oid = %[1]s`, oid))
	if err != nil || len(r.Rows) == 0 {
		return nil, err
	}
	rel := &relation{}
	return rel, json.Unmarshal([]byte(r.Rows[0][0]), rel)
}

// savedRow is a row as it was before the write.
type savedRow struct {
	rel     *relation
	vals    map[string]string // column → SQL literal
	deleted bool
	set     []string // columns to restore when the row is changed, not deleted
}

// key returns the values of cols in one text. ok is false when one of them is
// NULL, because a foreign key then refers to nothing.
func (r *savedRow) key(cols []string) (key string, ok bool) {
	vals := make([]string, len(cols))
	for i, c := range cols {
		if vals[i] = r.vals[c]; vals[i] == "NULL" {
			return "", false
		}
	}
	return strings.Join(vals, ","), true
}

// snapshot collects the rows that a write will change.
type snapshot struct {
	s         *db.Session
	relations map[string]*relation // by OID
	rows      []*savedRow          // in the order in which they were found
	byID      map[string]*savedRow
	warnings  []string
}

var errTooManyRows = fmt.Errorf("it affects more than %d rows", maxCapturedRows)

func newSnapshot(s *db.Session, root *relation) *snapshot {
	return &snapshot{s: s, relations: map[string]*relation{root.OID: root}, byID: map[string]*savedRow{}}
}

func (sn *snapshot) warn(format string, args ...any) {
	if w := fmt.Sprintf(format, args...); !slices.Contains(sn.warnings, w) {
		sn.warnings = append(sn.warnings, w)
	}
}

func (sn *snapshot) relation(oid string) (*relation, error) {
	if rel := sn.relations[oid]; rel != nil {
		return rel, nil
	}
	rel, err := loadRelation(sn.s, oid)
	if err == nil && rel == nil {
		err = fmt.Errorf("table %s was not found", oid)
	}
	sn.relations[oid] = rel
	return rel, err
}

// read returns the rows of rel for a FROM clause. A row that was found before is
// returned as the same object.
func (sn *snapshot) read(rel *relation, from string) ([]*savedRow, error) {
	id := "tableoid::text || ctid::text"
	if rel.Kind != "r" && rel.Kind != "p" { // a view or foreign table, which no foreign key refers to
		id = "'" + rel.OID + "/' || row_number() OVER ()"
	}
	cols := rel.columnNames(false)
	r, err := sn.s.Query(fmt.Sprintf("SELECT %s, %s FROM %s LIMIT %d", id, literalList(cols), from, maxCapturedRows+1))
	if err != nil {
		return nil, err
	}
	rows := make([]*savedRow, len(r.Rows))
	for i, raw := range r.Rows {
		row := sn.byID[raw[0]]
		if row == nil {
			row = &savedRow{rel: rel, vals: rowMap(cols, raw[1:])}
			sn.byID[raw[0]] = row
			sn.rows = append(sn.rows, row)
		}
		rows[i] = row
	}
	if len(sn.rows) > maxCapturedRows {
		return nil, errTooManyRows
	}
	return rows, nil
}

// change records that the write deletes rows of rel, or sets cols in them, and
// follows the foreign keys from there.
func (sn *snapshot) change(rel *relation, rows []*savedRow, deleted bool, cols []string) error {
	// Each row can only change a limited number of times, which ends the loop
	// for tables that refer to each other.
	var changed []*savedRow
	for _, row := range rows {
		switch {
		case row.deleted:
			continue
		case deleted:
			row.deleted = true
		default:
			fresh := false
			for _, c := range cols {
				if !slices.Contains(row.set, c) {
					row.set = append(row.set, c)
					fresh = true
				}
			}
			if !fresh {
				continue
			}
		}
		changed = append(changed, row)
	}
	if len(changed) == 0 {
		return nil
	}
	event := "UPDATE"
	if deleted {
		event = "DELETE"
	}
	sn.warnTriggers(rel, event)

	for _, fk := range rel.Refs {
		action := fk.OnDelete
		if !deleted {
			action = fk.OnUpdate
			if !slices.ContainsFunc(fk.RefCols, func(c string) bool { return slices.Contains(cols, c) }) {
				continue
			}
		}
		if action != "c" && action != "n" && action != "d" {
			continue
		}
		child, err := sn.relation(fk.Child)
		if err != nil {
			return err
		}
		keys := referencedKeys(rel, fk, changed)
		if len(keys) == 0 {
			continue
		}
		idents := make([]string, len(fk.Cols))
		for i, c := range fk.Cols {
			idents[i] = pgIdent(c)
		}
		found, err := sn.read(child, fmt.Sprintf("%s WHERE (%s) IN (%s)", child.fq(), strings.Join(idents, ", "), strings.Join(keys, ", ")))
		if err != nil {
			return err
		}
		if deleted && action == "c" {
			if err := sn.change(child, found, true, nil); err != nil {
				return err
			}
			continue
		}
		set := fk.Cols
		if deleted && len(fk.DeleteCols) > 0 {
			set = fk.DeleteCols
		}
		if len(found) > 0 {
			if len(child.PK) == 0 {
				sn.warn("rows of %s change through a foreign key, and it has no primary key to find them again", child.Name)
				continue
			}
			if action != "c" && slices.ContainsFunc(set, func(c string) bool { return slices.Contains(child.PK, c) }) {
				sn.warn("a foreign key changes the primary key of rows of %s", child.Name)
				continue
			}
		}
		if err := sn.change(child, found, false, set); err != nil {
			return err
		}
	}
	return nil
}

// referencedKeys returns the values that rows of a child table can refer to, as
// SQL row values. A key that contains NULL is never referred to.
func referencedKeys(rel *relation, fk foreignKey, rows []*savedRow) []string {
	var keys []string
	seen := map[string]bool{}
	for _, row := range rows {
		vals := make([]string, len(fk.RefCols))
		null := false
		for i, c := range fk.RefCols {
			null = null || row.vals[c] == "NULL"
			vals[i] = row.vals[c] + "::" + rel.typeOf(c)
		}
		key := "(" + strings.Join(vals, ", ") + ")"
		if !null && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

func (sn *snapshot) warnTriggers(rel *relation, event string) {
	for _, t := range rel.Triggers {
		if t.Type&triggerEvents[event] != 0 {
			sn.warn("trigger %s on %s can have changed other data", t.Name, rel.Name)
		}
	}
}

// statements returns the SQL that restores all rows, in the order in which it
// has to run: first the deleted rows, each one after the rows it refers to,
// and then the changed ones.
func (sn *snapshot) statements() ([]string, error) {
	// rows by table, columns of a foreign key, and their values
	children := map[string][]*savedRow{}
	indexed := map[string]bool{}
	index := func(fk foreignKey) string {
		name := fk.Child + "\x00" + strings.Join(fk.Cols, "\x00") + "\x00\x00"
		if !indexed[name] {
			indexed[name] = true
			for _, row := range sn.rows {
				if key, ok := row.key(fk.Cols); ok && row.deleted && row.rel.OID == fk.Child {
					children[name+key] = append(children[name+key], row)
				}
			}
		}
		return name
	}
	waitsFor := map[*savedRow]int{}
	followers := map[*savedRow][]*savedRow{}
	var ready []*savedRow
	deleted := 0
	for _, row := range sn.rows {
		if !row.deleted {
			continue
		}
		deleted++
		for _, fk := range row.rel.Refs {
			key, ok := row.key(fk.RefCols)
			if !ok {
				continue
			}
			for _, child := range children[index(fk)+key] {
				if child != row {
					followers[row] = append(followers[row], child)
					waitsFor[child]++
				}
			}
		}
	}
	for _, row := range sn.rows {
		if row.deleted && waitsFor[row] == 0 {
			ready = append(ready, row)
		}
	}
	var stmts []string
	for ; len(ready) > 0; ready = ready[1:] {
		row := ready[0]
		stmts = append(stmts, audit.InsertSQL(row.rel.fq(), row.rel.columnNames(true), row.rel.overriding(), row.vals))
		for _, next := range followers[row] {
			if waitsFor[next]--; waitsFor[next] == 0 {
				ready = append(ready, next)
			}
		}
	}
	if len(stmts) < deleted {
		return nil, errors.New("the deleted rows refer to each other in a circle")
	}
	for _, row := range sn.rows {
		if !row.deleted && len(row.set) > 0 {
			stmts = append(stmts, audit.UpdateSQL(row.rel.fq(), row.rel.PK, row.set, row.vals))
		}
	}
	return stmts, nil
}

// summary says how many rows were saved, for the restore file.
func (sn *snapshot) summary(root *relation) string {
	own, others := 0, map[string]int{}
	var names []string
	for _, row := range sn.rows {
		switch {
		case !row.deleted && len(row.set) == 0:
		case row.rel == root:
			own++
		default:
			if others[row.rel.Name] == 0 {
				names = append(names, row.rel.Name)
			}
			others[row.rel.Name]++
		}
	}
	text := strconv.Itoa(own) + " original row(s)"
	for _, n := range names {
		text += fmt.Sprintf(", %d of %s through foreign keys", others[n], n)
	}
	return text
}
