package db

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// Client wraps a pgx connection.
type Client struct {
	conn *pgx.Conn
	DSN  string

	ctx    context.Context // parent of every statement; cancelled by Close
	cancel context.CancelFunc
	// turn holds one token while the connection is in use, because it can only
	// run one statement at a time. See Exclusive.
	turn     chan struct{}
	txStatus atomic.Int32 // transaction status after the last statement

	timeout     time.Duration // limit per statement; 0 = none
	cancelGrace time.Duration // see defaultCancelGrace
}

// Null stands for a missing value (SQL NULL) in query results. PostgreSQL never
// sends a zero byte in a value, so it cannot be mistaken for the text "NULL".
const Null = "\x00NULL"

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
	c := &Client{conn: conn, DSN: dsn, cancelGrace: defaultCancelGrace, turn: make(chan struct{}, 1)}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.noteStatus()
	return c, nil
}

func isURL(s string) bool {
	return strings.HasPrefix(s, "postgres://") || strings.HasPrefix(s, "postgresql://")
}

// Needs says which connection details are neither in the address nor in the
// other arguments.
type Needs struct{ User, Password, DBName bool }

// Missing returns what has to be asked for before Connect.
func Missing(proxyURL, username, password, dbname string) Needs {
	needs := Needs{User: username == "", Password: password == "", DBName: dbname == ""}
	if !isURL(proxyURL) {
		return needs
	}
	needs.DBName = false // buildDSN has a default
	u, err := url.Parse(proxyURL)
	if err != nil {
		return Needs{} // for example several hosts; pgx reports what it cannot use
	}
	q := u.Query()
	user := u.User.Username()
	if user == "" {
		user = q.Get("user")
	}
	needs.User = needs.User && user == ""
	// The password in the URL belongs to the user in the URL.
	if _, ok := u.User.Password(); (ok || q.Has("password")) && (username == "" || username == user) {
		needs.Password = false
	}
	return needs
}

// buildDSN combines the address, which is a URL or host[:port], with the other
// arguments. An argument that is not empty wins over the same part of the URL;
// other parameters of the URL are kept.
func buildDSN(proxyURL, username, password, dbname, sslmode string) string {
	if isURL(proxyURL) {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return proxyURL // for example several hosts; pgx can read more than net/url
		}
		q := u.Query()
		if username != "" {
			q.Del("user")
			if old, ok := u.User.Password(); ok && password == "" && u.User.Username() == username {
				password = old
			}
			u.User = url.UserPassword(username, password)
			if password != "" {
				q.Del("password")
			}
		} else if password != "" {
			q.Del("password")
			u.User = url.UserPassword(u.User.Username(), password)
		}
		if dbname != "" {
			q.Del("dbname")
			q.Del("database")
			u.Path, u.RawPath = "/"+dbname, ""
		}
		if sslmode != "" {
			q.Set("sslmode", sslmode)
		}
		if strings.Trim(u.Path, "/") == "" && !q.Has("dbname") && !q.Has("database") {
			u.Path = "/postgres"
		}
		u.RawQuery = q.Encode()
		return u.String()
	}

	host, port := proxyURL, "5432"
	if idx := strings.LastIndex(proxyURL, ":"); idx != -1 {
		// Distinguish host:port from IPv6 [::1]:5432.
		if !strings.Contains(proxyURL[idx:], "]") {
			host, port = proxyURL[:idx], proxyURL[idx+1:]
		}
	}
	u := url.URL{Scheme: "postgres", User: url.UserPassword(username, password), Host: host + ":" + port, Path: "/" + dbname}
	if sslmode != "" {
		u.RawQuery = url.Values{"sslmode": {sslmode}}.Encode()
	}
	return u.String()
}

// Close cancels any running statement and closes the underlying connection.
func (c *Client) Close() {
	c.cancel()
	c.CloseWhenIdle()
}

// CloseWhenIdle waits for running statements to finish, then closes the
// underlying connection.
func (c *Client) CloseWhenIdle() {
	c.turn <- struct{}{}
	defer func() { <-c.turn }()
	c.cancel()
	_ = c.conn.Close(context.Background())
	c.noteStatus()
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

// literal quotes s as a SQL string.
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// DescribeTable returns column info for a given table. filled_in is YES for
// columns that the database always fills in itself: identity and generated
// columns, and those with a sequence as default.
func (c *Client) DescribeTable(schema, table string) (*QueryResult, error) {
	if schema == "" {
		schema = "public"
	}
	return c.Query(fmt.Sprintf(`
		SELECT
			column_name,
			data_type,
			COALESCE(character_maximum_length::text, numeric_precision::text, '') AS length,
			is_nullable,
			COALESCE(column_default, '') AS column_default,
			udt_name,
			CASE WHEN is_identity = 'YES' OR is_generated = 'ALWAYS' OR column_default LIKE 'nextval(%%'
				THEN 'YES' ELSE 'NO' END AS filled_in,
			CASE WHEN is_generated = 'ALWAYS' THEN 'GENERATED'
				WHEN identity_generation = 'ALWAYS' THEN 'IDENTITY' ELSE '' END AS always
		FROM information_schema.columns
		WHERE table_schema = %s AND table_name = %s
		ORDER BY ordinal_position
	`, literal(schema), literal(table)))
}

// Table is a summary of a table or view.
type Table struct {
	EstRows int64    // planner estimate; -1 if unknown
	PK      []string // primary key columns in key order
	Indexes int64
	Kind    string // pg_class.relkind: r table, p partitioned, v view, …
}

// TableInfo returns a summary of a table without scanning it. A table that does
// not exist gives the zero value.
func (c *Client) TableInfo(schema, table string) (Table, error) {
	var info Table
	err := c.Exclusive(context.Background(), func(s *Session) (err error) {
		info, err = s.TableInfo(schema, table)
		return err
	})
	return info, err
}

// TableInfo is Client.TableInfo within a session.
func (s *Session) TableInfo(schema, table string) (info Table, err error) {
	r, err := s.Query(fmt.Sprintf(`
		SELECT c.reltuples::bigint, c.relkind,
			(SELECT count(*) FROM pg_index i WHERE i.indrelid = c.oid),
			(SELECT COALESCE(json_agg(a.attname ORDER BY k.pos), '[]')
			 FROM pg_index i
			 CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY k(attnum, pos)
			 JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum
			 WHERE i.indrelid = c.oid AND i.indisprimary)
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = %s AND c.relname = %s`, literal(schema), literal(table)))
	if err != nil || len(r.Rows) == 0 {
		return Table{}, err
	}
	row := r.Rows[0]
	info.Kind = row[1]
	_, _ = fmt.Sscan(row[0], &info.EstRows)
	_, _ = fmt.Sscan(row[2], &info.Indexes)
	return info, json.Unmarshal([]byte(row[3]), &info.PK)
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

// Session is the exclusive use of a connection for several statements.
type Session struct {
	c    *Client
	stop context.Context
}

// Exclusive runs fn while no other goroutine can use the connection, which
// keeps a transaction free of foreign statements. When stop is done, the
// running statement is cancelled and no other one starts, see Session.Finish.
// fn must only use the session, and not the methods of the client.
func (c *Client) Exclusive(stop context.Context, fn func(s *Session) error) error {
	select {
	case c.turn <- struct{}{}:
	case <-stop.Done():
		return ErrCancelled
	}
	defer func() { <-c.turn }()
	return fn(&Session{c: c, stop: stop})
}

// Query executes any SQL and returns a QueryResult. It waits while another
// goroutine uses the connection.
func (c *Client) Query(sql string) (result *QueryResult, err error) {
	err = c.Exclusive(context.Background(), func(s *Session) error {
		result, err = s.Query(sql)
		return err
	})
	return result, err
}

// Query executes any SQL and returns a QueryResult.
func (s *Session) Query(sql string) (*QueryResult, error) { return s.run(s.stop, sql) }

// Finish is Query for statements that end a transaction or savepoint. They must
// run even after the user has cancelled.
func (s *Session) Finish(sql string) error {
	_, err := s.run(context.Background(), sql)
	return err
}

// InTransaction is Client.InTransaction within a session.
func (s *Session) InTransaction() bool { return s.c.InTransaction() }

// Closed reports whether the connection is gone.
func (s *Session) Closed() bool { return s.c.conn.IsClosed() }

func (s *Session) run(stop context.Context, sql string) (*QueryResult, error) {
	var result *QueryResult
	err := s.c.runStatement(stop, func(ctx context.Context) (err error) {
		result, err = s.c.query(ctx, sql)
		return err
	})
	s.c.noteStatus()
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
		raw := rows.RawValues()
		row := make([]string, len(raw))
		for i, v := range raw {
			row[i] = displayValue(v, result.ColumnOIDs[i])
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result.Tag = rows.CommandTag().String()
	return result, nil
}

// Exec executes a statement and returns its command tag.
func (c *Client) Exec(sql string) (string, error) {
	r, err := c.Query(sql)
	if err != nil {
		return "", err
	}
	return r.Tag, nil
}

// noteStatus remembers the transaction status for other goroutines.
func (c *Client) noteStatus() {
	status := c.conn.PgConn().TxStatus()
	if c.conn.IsClosed() {
		status = 'I'
	}
	c.txStatus.Store(int32(status))
}

// InTransaction reports whether a transaction block is open, including a failed
// one.
func (c *Client) InTransaction() bool { return c.txStatus.Load() != 'I' }

// TransactionFailed reports whether the open transaction has failed and can only
// be rolled back.
func (c *Client) TransactionFailed() bool { return c.txStatus.Load() == 'E' }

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

// displayValue returns a value as PostgreSQL formats it. The simple protocol
// sends every value as text, so no type needs decoding.
func displayValue(raw []byte, oid uint32) string {
	if raw == nil {
		return Null
	}
	if oid == pgtype.BoolOID {
		if string(raw) == "t" {
			return "true"
		}
		return "false"
	}
	return string(raw)
}
