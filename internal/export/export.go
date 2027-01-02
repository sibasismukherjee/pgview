// Package export writes query results to CSV or JSON files.
package export

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sibasismukherjee/pgview/internal/db"
)

// WriteCSV writes cols as a header row followed by rows to w.
// NULL values are written as empty strings.
func WriteCSV(w io.Writer, cols []string, rows [][]string) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(cols); err != nil {
		return err
	}
	for _, row := range rows {
		out := make([]string, len(row))
		for i, v := range row {
			if v == db.Null {
				out[i] = ""
			} else {
				out[i] = v
			}
		}
		if err := cw.Write(out); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteJSON writes an indented JSON array with one object per row to w. The keys
// have the order of cols. oids are the PostgreSQL types of the columns: numbers,
// booleans, and JSON are written as such, and everything else as text. NULL is
// null.
func WriteJSON(w io.Writer, cols []string, oids []uint32, rows [][]string) error {
	if len(rows) == 0 {
		_, err := io.WriteString(w, "[]\n")
		return err
	}
	keys := make([][]byte, len(cols))
	for i, name := range uniqueNames(cols) {
		keys[i] = jsonText(name)
	}
	out := bufio.NewWriter(w)
	var obj, indented bytes.Buffer
	for n, row := range rows {
		obj.Reset()
		obj.WriteByte('{')
		for i, v := range row {
			if i > 0 {
				obj.WriteByte(',')
			}
			obj.Write(keys[i])
			obj.WriteByte(':')
			obj.Write(jsonValue(v, oids[i]))
		}
		obj.WriteByte('}')
		indented.Reset()
		if err := json.Indent(&indented, obj.Bytes(), "  ", "  "); err != nil {
			return err
		}
		start := ",\n  "
		if n == 0 {
			start = "[\n  "
		}
		_, _ = out.WriteString(start) // Flush returns the error
		_, _ = out.Write(indented.Bytes())
	}
	_, _ = out.WriteString("\n]\n")
	return out.Flush()
}

// jsonValue returns a value of PostgreSQL as JSON. Numbers keep all digits.
func jsonValue(v string, oid uint32) []byte {
	if v == db.Null {
		return []byte("null")
	}
	switch oid {
	case pgtype.BoolOID, pgtype.JSONOID, pgtype.JSONBOID,
		pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.Float4OID, pgtype.Float8OID, pgtype.NumericOID:
		if json.Valid([]byte(v)) { // not NaN or Infinity
			return []byte(v)
		}
	}
	return jsonText(v)
}

func jsonText(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always works
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// uniqueNames adds a number to column names that occur again, because an object
// cannot have a key twice.
func uniqueNames(cols []string) []string {
	names := make([]string, len(cols))
	for i, name := range cols {
		unique := name
		for n := 2; slices.Contains(names[:i], unique) || unique != name && slices.Contains(cols, unique); n++ {
			unique = fmt.Sprintf("%s_%d", name, n)
		}
		names[i] = unique
	}
	return names
}
