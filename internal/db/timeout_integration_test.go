//go:build integration

package db

import (
	"errors"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// eachEndpoint runs the test on a direct connection and, if PGBOUNCER_ADDR is
// set, through PgBouncer in transaction mode.
func eachEndpoint(t *testing.T, test func(t *testing.T, c *Client)) {
	for name, addr := range map[string]string{
		"direct":    envOr("PGHOST", "localhost") + ":" + envOr("PGPORT", "5432"),
		"pgbouncer": os.Getenv("PGBOUNCER_ADDR"),
	} {
		t.Run(name, func(t *testing.T) {
			if addr == "" {
				t.Skip("PGBOUNCER_ADDR is not set")
			}
			c := connectTo(t, addr)
			test(t, c)
		})
	}
}

func connectTo(t *testing.T, addr string) *Client {
	t.Helper()
	c, err := Connect(addr, envOr("PGUSER", "postgres"), envOr("PGPASSWORD", "postgres"), envOr("PGDATABASE", "pgview_test"), "disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func wantTimeout(t *testing.T, err error, connClosed bool) {
	t.Helper()
	var timeout *TimeoutError
	if !errors.As(err, &timeout) || timeout.ConnClosed != connClosed {
		t.Fatalf("err = %v, want a TimeoutError with ConnClosed=%v", err, connClosed)
	}
}

func TestQueryTimeout_StopsQueryOnServer(t *testing.T) {
	eachEndpoint(t, func(t *testing.T, c *Client) {
		c.SetQueryTimeout(200 * time.Millisecond)
		// Several in a row: a late cancel must never hit the next statement.
		for range 5 {
			start := time.Now()
			_, err := c.Query("SELECT pg_sleep(30) /* timeout-" + t.Name() + " */")
			wantTimeout(t, err, false)
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("stopped after %v", d)
			}
			if r, err := c.Query("SELECT 1"); err != nil || r.Rows[0][0] != "1" {
				t.Fatalf("connection unusable after a timeout: %v", err)
			}
		}
		r, err := integClient.Query("SELECT count(*) FROM pg_stat_activity WHERE state = 'active' AND pid <> pg_backend_pid() AND query LIKE '%timeout-" + t.Name() + "%'")
		if err != nil || r.Rows[0][0] != "0" {
			t.Errorf("still running on the server: %v, %v", r, err)
		}
	})
}

func TestQueryTimeout_RollsBackWrite(t *testing.T) {
	eachEndpoint(t, func(t *testing.T, c *Client) {
		table := integSchema + ".timeout_write"
		if _, err := c.Exec("CREATE TABLE " + table + " (id int)"); err != nil {
			t.Fatal(err)
		}
		defer func() { _, _ = integClient.Exec("DROP TABLE " + table) }()
		c.SetQueryTimeout(300 * time.Millisecond)
		_, err := c.Exec("INSERT INTO " + table + " SELECT i FROM generate_series(1, 1000) i WHERE pg_sleep(0.05) IS NOT NULL")
		wantTimeout(t, err, false)
		r, err := c.Query("SELECT count(*) FROM " + table)
		if err != nil || r.Rows[0][0] != "0" {
			t.Errorf("rows after a timed-out write: %v, %v", r, err)
		}
	})
}

func TestQueryTimeout_LeavesNoServerState(t *testing.T) {
	eachEndpoint(t, func(t *testing.T, c *Client) {
		c.SetQueryTimeout(time.Minute)
		r, err := c.Query("SHOW statement_timeout")
		if err != nil || r.Rows[0][0] != "0" {
			t.Errorf("statement_timeout = %v, %v; want it untouched", r, err)
		}
		// Not allowed in a transaction block, so this fails if one is opened.
		if _, err := c.Exec("VACUUM " + integSchema + ".products"); err != nil {
			t.Errorf("VACUUM: %v", err)
		}
	})
}

func TestQueryTimeout_KeepsOtherErrorsAndZeroDisables(t *testing.T) {
	eachEndpoint(t, func(t *testing.T, c *Client) {
		c.SetQueryTimeout(time.Minute)
		if _, err := c.Query("SELECT nope"); err == nil || !strings.Contains(err.Error(), "SQLSTATE 42703") {
			t.Errorf("err = %v, want undefined column", err)
		}
		c.SetQueryTimeout(0)
		if _, err := c.Query("SELECT pg_sleep(0.3)"); err != nil {
			t.Errorf("no limit: %v", err)
		}
	})
}

// A server that has become unreachable cannot confirm the cancel request. The
// client must give up instead of hanging.
func TestQueryTimeout_UnresponsiveServer(t *testing.T) {
	upstream := envOr("PGHOST", "localhost") + ":" + envOr("PGPORT", "5432")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	var frozen atomic.Bool
	pipe := func(dst, src net.Conn) {
		buf := make([]byte, 4096)
		for {
			n, err := src.Read(buf)
			if err != nil {
				_ = dst.Close()
				return
			}
			if !frozen.Load() {
				_, _ = dst.Write(buf[:n])
			}
		}
	}
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", upstream)
			if err != nil {
				_ = in.Close()
				continue
			}
			go pipe(out, in)
			go pipe(in, out)
		}
	}()

	c := connectTo(t, l.Addr().String())
	c.cancelGrace = 300 * time.Millisecond
	c.SetQueryTimeout(200 * time.Millisecond)
	if _, err := c.Query("SELECT 1"); err != nil {
		t.Fatal(err)
	}
	frozen.Store(true)
	start := time.Now()
	_, err = c.Query("SELECT 1")
	wantTimeout(t, err, true)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("gave up after %v", d)
	}
}
