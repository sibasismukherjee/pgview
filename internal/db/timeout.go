package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// defaultCancelGrace is how long the server gets to react to a cancel
	// request before the connection is closed.
	defaultCancelGrace = 5 * time.Second

	// cancelSettle separates a delivered cancel request from the next
	// statement: PostgreSQL signals the backend asynchronously, so without a
	// pause a late cancel could hit the wrong statement.
	cancelSettle = 100 * time.Millisecond

	sqlstateQueryCanceled = "57014"
)

// TimeoutError reports a statement that was stopped by the query timeout.
type TimeoutError struct {
	Limit time.Duration
	// ConnClosed is set when the server did not react to the cancel request.
	// The connection is gone and the outcome of the statement is unknown.
	ConnClosed bool
}

func (e *TimeoutError) Error() string {
	if e.ConnClosed {
		return fmt.Sprintf("no response from the server %s after the query timeout; connection closed, the statement may still have been applied",
			FormatTimeout(e.Limit))
	}
	return fmt.Sprintf("stopped by pgview's query timeout (%s); change it with query_timeout in config.yml, -query-timeout, or in the saved connection",
		FormatTimeout(e.Limit))
}

// FormatTimeout formats d without trailing zero units: "1m", not "1m0s".
func FormatTimeout(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// SetQueryTimeout limits the run time of every following statement; 0 means no
// limit. It must not be called while a statement is running.
func (c *Client) SetQueryTimeout(d time.Duration) {
	c.timeout = d
}

// withTimeout runs one statement under the query timeout.
//
// The limit is enforced with a cancel request rather than statement_timeout:
// a SET does not stick (and leaks to other clients) behind PgBouncer in
// transaction mode, and SET LOCAL would need a transaction, which statements
// such as VACUUM do not allow. The server ends a cancelled statement with a
// regular error, so the connection stays usable.
func (c *Client) withTimeout(run func(ctx context.Context) error) error {
	if c.timeout <= 0 {
		return run(c.ctx)
	}
	ctx, abandon := context.WithCancel(c.ctx)
	defer abandon()

	cancelSent := make(chan struct{})
	soft := time.AfterFunc(c.timeout, func() {
		defer close(cancelSent)
		cancelCtx, stop := context.WithTimeout(c.ctx, c.cancelGrace)
		defer stop()
		_ = c.conn.PgConn().CancelRequest(cancelCtx)
	})
	// pgx closes the connection when the context of a running statement ends.
	hard := time.AfterFunc(c.timeout+c.cancelGrace, abandon)

	err := run(ctx)
	hard.Stop()
	if soft.Stop() {
		return err // finished within the limit
	}
	<-cancelSent
	if err == nil {
		time.Sleep(cancelSettle) // finished just as the cancel request went out
		return nil
	}
	if c.ctx.Err() == nil && ctx.Err() != nil {
		return &TimeoutError{Limit: c.timeout, ConnClosed: true}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == sqlstateQueryCanceled {
		return &TimeoutError{Limit: c.timeout}
	}
	time.Sleep(cancelSettle)
	return err
}
