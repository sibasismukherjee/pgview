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

// ErrCancelled reports a statement that was stopped, or not started, because
// the user cancelled it.
var ErrCancelled = errors.New("cancelled")

// runStatement runs one statement under the query timeout, and stops it on the
// server when stop is done.
//
// The limit is enforced with a cancel request rather than statement_timeout:
// a SET does not stick (and leaks to other clients) behind PgBouncer in
// transaction mode, and SET LOCAL would need a transaction, which statements
// such as VACUUM do not allow. The server ends a cancelled statement with a
// regular error, so the connection stays usable.
func (c *Client) runStatement(stop context.Context, run func(ctx context.Context) error) error {
	if stop.Err() != nil {
		return ErrCancelled
	}
	ctx, abandon := context.WithCancel(c.ctx)
	defer abandon()

	var limit <-chan time.Time
	if c.timeout > 0 {
		timer := time.NewTimer(c.timeout)
		defer timer.Stop()
		limit = timer.C
	}
	finished := make(chan struct{})
	reason := make(chan error, 1) // why the statement was stopped, or nil
	go func() {
		var why error
		select {
		case <-finished:
			reason <- nil
			return
		case <-limit:
			why = &TimeoutError{Limit: c.timeout}
		case <-stop.Done():
			why = ErrCancelled
		}
		// pgx closes the connection when the context of a running statement ends.
		hard := time.AfterFunc(c.cancelGrace, abandon)
		defer hard.Stop()
		cancelCtx, done := context.WithTimeout(c.ctx, c.cancelGrace)
		defer done()
		_ = c.conn.PgConn().CancelRequest(cancelCtx)
		<-finished
		reason <- why
	}()

	err := run(ctx)
	close(finished)
	why := <-reason
	if why == nil {
		return err // not stopped
	}
	if err == nil {
		time.Sleep(cancelSettle) // finished just as the cancel request went out
		return nil
	}
	if c.ctx.Err() == nil && ctx.Err() != nil {
		if errors.Is(why, ErrCancelled) {
			return errors.New("no response from the server to the cancel request; connection closed, the statement may still have been applied")
		}
		return &TimeoutError{Limit: c.timeout, ConnClosed: true}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == sqlstateQueryCanceled {
		return why
	}
	time.Sleep(cancelSettle)
	return err
}
