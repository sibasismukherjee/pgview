package db

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Client wraps a pgx connection.
type Client struct {
	conn *pgx.Conn
	DSN  string

	ctx    context.Context // parent of every statement; cancelled by Close
	cancel context.CancelFunc
	// inUse is read-locked while a statement runs, so the connection is never
	// closed underneath a background goroutine that is still using it.
	inUse sync.RWMutex

	timeout     time.Duration // limit per statement; 0 = none
	cancelGrace time.Duration // see defaultCancelGrace
}

// QueryResult holds column names and string-formatted rows.
type QueryResult struct {
	Columns    []string
	ColumnOIDs []uint32 // PostgreSQL data type OID for each column
	Rows       [][]string
	Tag        string // e.g. "INSERT 0 1", "UPDATE 3"
}

// Connect builds a DSN from the provided components and opens a connection.
// Simple query protocol is used unconditionally: it is compatible with direct
// PostgreSQL, PgBouncer session mode, and PgBouncer transaction mode alike.
// Extended protocol (prepared-statement caching) cannot be probed reliably
// for transaction-mode poolers — both probe queries often hit the same backend
// and appear to succeed, only to fail when a real query is routed elsewhere.
// For a human-operated TUI the efficiency difference is imperceptible.
func Connect(proxyURL, username, password, dbname, sslmode string) (*Client, error) {
	return ConnectContext(context.Background(), proxyURL, username, password, dbname, sslmode)
}

// ConnectContext is Connect with a context that bounds the connection attempt.
// The context has no effect on the client once ConnectContext has returned.
func ConnectContext(ctx context.Context, proxyURL, username, password, dbname, sslmode string) (*Client, error) {
	dsn := buildDSN(proxyURL, username, password, dbname, sslmode)
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	config.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, DSN: dsn, cancelGrace: defaultCancelGrace}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	return c, nil
}

func buildDSN(proxyURL, username, password, dbname, sslmode string) string {
	// Already a full postgres DSN — inject credentials if missing.
	if strings.HasPrefix(proxyURL, "postgres://") || strings.HasPrefix(proxyURL, "postgresql://") {
		u, err := url.Parse(proxyURL)
		if err == nil {
			if username != "" {
				u.User = url.UserPassword(username, password)
			}
			if dbname != "" && (u.Path == "" || u.Path == "/") {
				u.Path = "/" + dbname
			}
			q := u.Query()
			if sslmode != "" {
				q.Set("sslmode", sslmode)
			}
			u.RawQuery = q.Encode()
			return u.String()
		}
	}

	// Treat as host or host:port.
	host := proxyURL
	port := "5432"
	if idx := strings.LastIndex(proxyURL, ":"); idx != -1 {
		// Distinguish host:port from IPv6 [::1]:5432.
		if !strings.Contains(proxyURL[idx:], "]") {
			host = proxyURL[:idx]
			port = proxyURL[idx+1:]
		}
	}

	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
		url.QueryEscape(username),
		url.QueryEscape(password),
		host, port, dbname, sslmode)
}

// Close cancels any running statement and closes the underlying connection.
func (c *Client) Close() {
	c.cancel()
	c.CloseWhenIdle()
}

// CloseWhenIdle waits for running statements to finish, then closes the
// underlying connection.
func (c *Client) CloseWhenIdle() {
	c.inUse.Lock()
	defer c.inUse.Unlock()
	c.cancel()
	_ = c.conn.Close(context.Background())
}

// CurrentDB returns the name of the connected database.
func (c *Client) CurrentDB() string {
	r, err := c.Query("SELECT current_database()")
	if err != nil || len(r.Rows) == 0 {
		return "?"
	}
	return r.Rows[0][0]
}

// CurrentUser returns the connected role name.
func (c *Client) CurrentUser() string {
	r, err := c.Query("SELECT current_user")
	if err != nil || len(r.Rows) == 0 {
		return "?"
	}
	return r.Rows[0][0]
}

// ListTables returns all user-visible tables and views.
func (c *Client) ListTables() (*QueryResult, error) {
	return c.Query(`
		SELECT table_schema, table_name, table_type
		FROM information_schema.tables
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')
		ORDER BY table_schema, table_name
	`)
}

// DescribeTable returns column info for a given table.
func (c *Client) DescribeTable(schema, table string) (*QueryResult, error) {
	if schema == "" {
		schema = "public"
	}
	sql := fmt.Sprintf(`
		SELECT
			column_name,
			data_type,
			COALESCE(character_maximum_length::text, numeric_precision::text, '') AS length,
			is_nullable,
			COALESCE(column_default, '') AS column_default,
			udt_name
		FROM information_schema.columns
		WHERE table_schema = '%s' AND table_name = '%s'
		ORDER BY ordinal_position
	`, schema, table)
	return c.Query(sql)
}

// TableInfo returns a quick metadata summary for a table without a full table
// scan: estimated row count from planner stats, primary key columns, and the
// number of indexes. Errors are silently ignored — callers treat missing data
// as informational only.
func (c *Client) TableInfo(schema, table string) (estRows int64, pkCols string, idxCount int64) {
	if r, err := c.Query(fmt.Sprintf(
		`SELECT reltuples::bigint FROM pg_class c
		 JOIN pg_namespace n ON c.relnamespace = n.oid
		 WHERE n.nspname = '%s' AND c.relname = '%s'`, schema, table,
	)); err == nil && len(r.Rows) > 0 {
		_, _ = fmt.Sscanf(r.Rows[0][0], "%d", &estRows)
	}
	if r, err := c.Query(fmt.Sprintf(
		`SELECT COALESCE(string_agg(kcu.column_name, ', ' ORDER BY kcu.ordinal_position), '')
		 FROM information_schema.table_constraints tc
		 JOIN information_schema.key_column_usage kcu
		   USING (constraint_name, table_schema, table_name)
		 WHERE tc.constraint_type = 'PRIMARY KEY'
		   AND tc.table_schema = '%s' AND tc.table_name = '%s'`, schema, table,
	)); err == nil && len(r.Rows) > 0 {
		pkCols = r.Rows[0][0]
	}
	if r, err := c.Query(fmt.Sprintf(
		`SELECT COUNT(*) FROM pg_indexes
		 WHERE schemaname = '%s' AND tablename = '%s'`, schema, table,
	)); err == nil && len(r.Rows) > 0 {
		_, _ = fmt.Sscanf(r.Rows[0][0], "%d", &idxCount)
	}
	return
}

// PrimaryKey returns the primary key columns of a table, or none.
func (c *Client) PrimaryKey(schema, table string) ([]string, error) {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	r, err := c.Query(fmt.Sprintf(`
		SELECT a.attname
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = ANY(i.indkey)
		WHERE i.indisprimary AND n.nspname = %s AND c.relname = %s
		ORDER BY a.attnum`, quote(schema), quote(table)))
	if err != nil {
		return nil, err
	}
	cols := make([]string, len(r.Rows))
	for i, row := range r.Rows {
		cols[i] = row[0]
	}
	return cols, nil
}

// ListSchemas returns all non-system schemas.
func (c *Client) ListSchemas() (*QueryResult, error) {
	return c.Query(`
		SELECT schema_name
		FROM information_schema.schemata
		WHERE schema_name NOT IN ('pg_catalog', 'information_schema', 'pg_toast')
		ORDER BY schema_name
	`)
}

// Query executes any SQL and returns a QueryResult.
func (c *Client) Query(sql string) (*QueryResult, error) {
	c.inUse.RLock()
	defer c.inUse.RUnlock()
	var result *QueryResult
	err := c.withTimeout(func(ctx context.Context) (err error) {
		result, err = c.query(ctx, sql)
		return err
	})
	if err != nil {
		return nil, formatPgError(err)
	}
	return result, nil
}

func (c *Client) query(ctx context.Context, sql string) (*QueryResult, error) {
	rows, err := c.conn.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := &QueryResult{}
	for _, fd := range rows.FieldDescriptions() {
		result.Columns = append(result.Columns, fd.Name)
		result.ColumnOIDs = append(result.ColumnOIDs, fd.DataTypeOID)
	}

	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := make([]string, len(vals))
		for i, v := range vals {
			row[i] = formatValue(v)
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result.Tag = rows.CommandTag().String()
	return result, nil
}

// Exec executes a statement that returns no rows (INSERT/UPDATE/DELETE).
func (c *Client) Exec(sql string) (string, error) {
	c.inUse.RLock()
	defer c.inUse.RUnlock()
	var tag pgconn.CommandTag
	err := c.withTimeout(func(ctx context.Context) (err error) {
		tag, err = c.conn.Exec(ctx, sql)
		return err
	})
	if err != nil {
		return "", formatPgError(err)
	}
	return tag.String(), nil
}

func formatPgError(err error) error {
	if pgErr, ok := err.(*pgconn.PgError); ok {
		msg := pgErr.Message
		if pgErr.Detail != "" {
			msg += "\nDETAIL: " + pgErr.Detail
		}
		if pgErr.Hint != "" {
			msg += "\nHINT: " + pgErr.Hint
		}
		return fmt.Errorf("%s (SQLSTATE %s)", msg, pgErr.Code)
	}
	return err
}

// formatValue converts a pgx row value to a display string without mangling
// binary types. Notably [16]byte (UUID) and []byte (bytea) are rendered as
// their standard text representations rather than Go's default %v output.
func formatValue(v interface{}) string {
	if v == nil {
		return "NULL"
	}
	switch val := v.(type) {
	case [16]byte:
		// UUID — format as xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx
		return fmt.Sprintf("%x-%x-%x-%x-%x",
			val[0:4], val[4:6], val[6:8], val[8:10], val[10:16])
	case []byte:
		// bytea — render as \x<hex> (PostgreSQL hex escape format)
		return fmt.Sprintf(`\x%x`, val)
	case []any:
		// PostgreSQL array — pgx returns []any for array OIDs in simple protocol.
		// fmt.Sprintf("%v", []any{"tag"}) = "[tag]" which tview interprets as a
		// colour tag and renders blank. Format as {elem1,elem2} instead.
		parts := make([]string, len(val))
		for i, elem := range val {
			parts[i] = formatValue(elem)
		}
		return "{" + strings.Join(parts, ",") + "}"
	default:
		return fmt.Sprintf("%v", val)
	}
}
