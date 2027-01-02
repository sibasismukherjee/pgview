package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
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
	drainTime   time.Duration // see defaultDrainTime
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
	Truncated  bool   // there are more rows, see Session.QueryAll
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
		return nil, tidyConnectError(err)
	}
	c := &Client{conn: conn, DSN: dsn, cancelGrace: defaultCancelGrace, drainTime: defaultDrainTime, turn: make(chan struct{}, 1)}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.noteStatus()
	return c, nil
}

// connectError is a connection error that only tells what helps the user.
type connectError struct {
	text string
	err  error
}

func (e *connectError) Error() string { return e.text }
func (e *connectError) Unwrap() error { return e.err }

// tidyConnectError leaves out the attempt with TLS on a server without it, when
// another attempt shows the real reason. pgx lists every attempt.
func tidyConnectError(err error) error {
	var failed *pgconn.ConnectError
	if !errors.As(err, &failed) {
		return err
	}
	attempts, ok := failed.Unwrap().(interface{ Unwrap() []error })
	if !ok {
		return err
	}
	var reasons []string
	for _, attempt := range attempts.Unwrap() {
		text := attempt.Error()
		if !strings.Contains(text, "server refused TLS connection") && !slices.Contains(reasons, text) {
			reasons = append(reasons, text)
		}
	}
	if len(reasons) == 0 {
		return err
	}
	return &connectError{text: strings.Join(reasons, "\n"), err: err}
}

// Server says how another program connects to the same database. It has no
// password.
type Server struct {
	Host    string
	Port    uint16
	User    string
	DBName  string
	SSLMode string // empty if it was not given
}

// Server returns the address and login of the connection.
func (c *Client) Server() Server {
	config := c.conn.Config()
	s := Server{Host: config.Host, Port: config.Port, User: config.User, DBName: config.Database}
	if u, err := url.Parse(c.DSN); err == nil {
		s.SSLMode = u.Query().Get("sslmode")
	}
	return s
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

// ListTables returns all tables and views that the user can use. It follows
// information_schema.tables, which lacks materialized views.
func (c *Client) ListTables() (*QueryResult, error) {
	return c.Query(`
		SELECT n.nspname AS table_schema, c.relname AS table_name,
			CASE
				WHEN n.oid = pg_my_temp_schema() THEN 'LOCAL TEMPORARY'
				WHEN c.relkind = 'v' THEN 'VIEW'
				WHEN c.relkind = 'm' THEN 'MATERIALIZED VIEW'
				WHEN c.relkind = 'f' THEN 'FOREIGN'
				ELSE 'BASE TABLE'
			END AS table_type
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f')
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND NOT pg_is_other_temp_schema(n.oid)
		  AND (pg_has_role(c.relowner, 'USAGE')
			OR has_table_privilege(c.oid, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER')
			OR has_any_column_privilege(c.oid, 'SELECT, INSERT, UPDATE, REFERENCES'))
		ORDER BY n.nspname, c.relname
	`)
}

// literal quotes s as a SQL string.
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// DescribeTable returns column info for a table, view, or materialized view.
// data_type and udt_name are as in information_schema.columns; full_type
// includes the element type, name, or length, such as "text[]". filled_in is YES
// for columns that the database always fills in itself: identity and generated
// columns, and those with a sequence as default.
func (c *Client) DescribeTable(schema, table string) (*QueryResult, error) {
	if schema == "" {
		schema = "public"
	}
	return c.Query(fmt.Sprintf(`
		SELECT
			column_name, data_type, full_type, is_nullable, column_default, udt_name,
			CASE WHEN identity <> '' OR generated <> '' OR column_default LIKE 'nextval(%%'
				THEN 'YES' ELSE 'NO' END AS filled_in,
			CASE WHEN generated <> '' THEN 'GENERATED'
				WHEN identity = 'a' THEN 'IDENTITY' ELSE '' END AS always
		FROM (
			SELECT
				a.attnum,
				a.attname AS column_name,
				CASE WHEN base.typelem <> 0 AND base.typlen = -1 THEN 'ARRAY'
					WHEN bn.nspname = 'pg_catalog' THEN format_type(base.oid, NULL)
					ELSE 'USER-DEFINED' END AS data_type,
				format_type(a.atttypid, a.atttypmod) AS full_type,
				CASE WHEN a.attnotnull OR (t.typtype = 'd' AND t.typnotnull) THEN 'NO' ELSE 'YES' END AS is_nullable,
				CASE WHEN COALESCE(to_jsonb(a)->>'attgenerated', '') <> '' THEN ''
					ELSE COALESCE(pg_get_expr(d.adbin, d.adrelid), '') END AS column_default,
				base.typname AS udt_name,
				COALESCE(to_jsonb(a)->>'attidentity', '') AS identity,
				COALESCE(to_jsonb(a)->>'attgenerated', '') AS generated
			FROM pg_attribute a
			JOIN pg_class c ON c.oid = a.attrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_type t ON t.oid = a.atttypid
			JOIN pg_type base ON base.oid = CASE WHEN t.typtype = 'd' THEN t.typbasetype ELSE t.oid END
			JOIN pg_namespace bn ON bn.oid = base.typnamespace
			LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
			WHERE n.nspname = %s AND c.relname = %s AND a.attnum > 0 AND NOT a.attisdropped
				AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
		) cols
		ORDER BY attnum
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

// QueryAll is Query for several statements. It returns the result of each one,
// with at most maxRows rows; 0 means all.
//
// Further rows are read and dropped, so that the statement completes. With
// mayStop, it is cancelled instead when that takes too long. That undoes what it
// has done, so it is only for a single statement that reads. In a transaction
// the statement is never cancelled: that would end the transaction.
func (s *Session) QueryAll(sql string, maxRows int, mayStop bool) ([]*QueryResult, error) {
	stop, cancel := context.WithCancel(s.stop)
	defer cancel()
	mayStop = mayStop && !s.InTransaction()
	var partial *QueryResult
	results, err := s.runAll(stop, sql, maxRows, func(result *QueryResult) {
		if mayStop && partial == nil {
			partial = result
			time.AfterFunc(s.c.drainTime, cancel)
		}
	})
	var timeout *TimeoutError
	stopped := errors.Is(err, ErrCancelled) && s.stop.Err() == nil || errors.As(err, &timeout) && !timeout.ConnClosed
	if partial != nil && stopped {
		return []*QueryResult{partial}, nil
	}
	return results, err
}

// defaultDrainTime is how long QueryAll reads on for rows that it drops.
const defaultDrainTime = time.Second

func (s *Session) run(stop context.Context, sql string) (*QueryResult, error) {
	results, err := s.runAll(stop, sql, 0, nil)
	if err != nil {
		return nil, err
	}
	return results[0], nil
}

func (s *Session) runAll(stop context.Context, sql string, maxRows int, full func(*QueryResult)) ([]*QueryResult, error) {
	var results []*QueryResult
	err := s.c.runStatement(stop, func(ctx context.Context) (err error) {
		results, err = s.c.query(ctx, sql, maxRows, full)
		return err
	})
	s.c.noteStatus()
	if err != nil {
		return nil, formatPgError(err)
	}
	return results, nil
}

// query returns one result per statement, and at least one. full is called with
// a result that has maxRows rows when there is another one.
func (c *Client) query(ctx context.Context, sql string, maxRows int, full func(*QueryResult)) ([]*QueryResult, error) {
	pg := c.conn.PgConn()
	// The quoting of values in the SQL that pgview writes depends on these.
	for name, want := range map[string]string{"standard_conforming_strings": "on", "client_encoding": "UTF8"} {
		if got := pg.ParameterStatus(name); got != want && !pg.IsClosed() {
			return nil, fmt.Errorf("pgview needs the setting %s = %s, but it is %q", name, want, got)
		}
	}

	var results []*QueryResult
	all := pg.Exec(ctx, sql)
	for all.NextResult() {
		rows := all.ResultReader()
		result := &QueryResult{}
		for _, fd := range rows.FieldDescriptions() {
			result.Columns = append(result.Columns, fd.Name)
			result.ColumnOIDs = append(result.ColumnOIDs, fd.DataTypeOID)
		}
		for rows.NextRow() {
			if maxRows > 0 && len(result.Rows) == maxRows {
				if !result.Truncated && full != nil {
					full(result)
				}
				result.Truncated = true
				continue
			}
			raw := rows.Values()
			row := make([]string, len(raw))
			for i, v := range raw {
				row[i] = displayValue(v, result.ColumnOIDs[i])
			}
			result.Rows = append(result.Rows, row)
		}
		tag, _ := rows.Close() // all.Close returns the error
		result.Tag = tag.String()
		results = append(results, result)
	}
	if err := all.Close(); err != nil {
		return nil, err
	}
	if len(results) == 0 {
		results = []*QueryResult{{}} // only comments
	}
	return results, nil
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
