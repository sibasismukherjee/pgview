package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func staging() Connection {
	return Connection{Name: "staging", Host: "db.example.com", Port: 6432, DBName: "orders", User: "alice", SSLMode: "require"}
}

func tempFile(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "nested", "connections.json")
}

func mustLoad(t *testing.T, path string) []Connection {
	t.Helper()
	conns, err := LoadConnections(path)
	if err != nil {
		t.Fatalf("LoadConnections: %v", err)
	}
	return conns
}

func TestLoadConnections_MissingFileIsEmpty(t *testing.T) {
	if conns := mustLoad(t, tempFile(t)); len(conns) != 0 {
		t.Errorf("got %v, want none", conns)
	}
}

func TestAddConnection_RoundTrip(t *testing.T) {
	path := tempFile(t)
	if err := AddConnection(path, staging()); err != nil {
		t.Fatal(err)
	}
	conns := mustLoad(t, path)
	if len(conns) != 1 || conns[0] != staging() {
		t.Errorf("got %+v, want [%+v]", conns, staging())
	}
	if runtime.GOOS != "windows" { // Windows has no Unix permission bits
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("file mode = %o, want 600", perm)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestAddConnection_AppliesDefaults(t *testing.T) {
	path := tempFile(t)
	if err := AddConnection(path, Connection{Name: " local ", Host: " localhost ", User: "me"}); err != nil {
		t.Fatal(err)
	}
	want := Connection{Name: "local", Host: "localhost", Port: 5432, DBName: "postgres", User: "me", SSLMode: "prefer"}
	if got := mustLoad(t, path)[0]; got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAddConnection_Rejects(t *testing.T) {
	tests := map[string]struct {
		edit func(*Connection)
		want string
	}{
		"no name":       {func(c *Connection) { c.Name = " " }, "name is required"},
		"control chars": {func(c *Connection) { c.Name = "a\nb" }, "control characters"},
		"no host":       {func(c *Connection) { c.Host = "" }, "host is required"},
		"URL as host":   {func(c *Connection) { c.Host = "postgres://bob:secret@db" }, "not a URL"},
		"host:port":     {func(c *Connection) { c.Host = "db:5432" }, "must not include a port"},
		"port range":    {func(c *Connection) { c.Port = 70000 }, "out of range"},
		"negative port": {func(c *Connection) { c.Port = -1 }, "out of range"},
		"no user":       {func(c *Connection) { c.User = "" }, "user is required"},
		"bad sslmode":   {func(c *Connection) { c.SSLMode = "maybe" }, "sslmode"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			path := tempFile(t)
			c := staging()
			tc.edit(&c)
			err := AddConnection(path, c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
				t.Error("a rejected profile must not create the file")
			}
		})
	}
}

func TestAddConnection_RejectsDuplicateName(t *testing.T) {
	path := tempFile(t)
	if err := AddConnection(path, staging()); err != nil {
		t.Fatal(err)
	}
	if err := AddConnection(path, staging()); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("err = %v, want already exists", err)
	}
}

func TestUpdateConnection(t *testing.T) {
	path := tempFile(t)
	other := staging()
	other.Name = "prod"
	for _, c := range []Connection{staging(), other} {
		if err := AddConnection(path, c); err != nil {
			t.Fatal(err)
		}
	}

	renamed := staging()
	renamed.Name, renamed.Port = "qa", 5433
	if err := UpdateConnection(path, "staging", renamed); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, path); got[0] != renamed || got[1] != other {
		t.Errorf("got %+v", got)
	}
	if err := UpdateConnection(path, "qa", other); err == nil {
		t.Error("renaming onto an existing profile must fail")
	}
	if err := UpdateConnection(path, "staging", staging()); err == nil {
		t.Error("updating a missing profile must fail")
	}
}

func TestDeleteConnection(t *testing.T) {
	path := tempFile(t)
	if err := AddConnection(path, staging()); err != nil {
		t.Fatal(err)
	}
	if err := DeleteConnection(path, "nope"); err == nil {
		t.Error("deleting a missing profile must fail")
	}
	if err := DeleteConnection(path, "staging"); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, path); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
}

func TestMalformedFileIsReportedAndKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.json")
	for _, content := range []string{
		`{"connections": [`,
		`{"connections": [{"name": "a", "user": "u"}]}`,
		`{"connections": [{"name": "a", "host": "h", "user": "u"}, {"name": "a", "host": "h", "user": "u"}]}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConnections(path); err == nil {
			t.Errorf("LoadConnections accepted %s", content)
		}
		if err := AddConnection(path, staging()); err == nil {
			t.Errorf("AddConnection accepted %s", content)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("malformed file was overwritten with %s", got)
		}
	}
}

func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "connections.json")
	if err := os.WriteFile(target, []byte(`{"connections": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := AddConnection(link, staging()); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced by a regular file")
	}
	if got := mustLoad(t, target); len(got) != 1 {
		t.Errorf("target has %d connections, want 1", len(got))
	}
}

func TestConnectionURL(t *testing.T) {
	if got, want := staging().URL(), "postgres://db.example.com:6432/orders?sslmode=require"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	v6, err := Connection{Name: "v6", Host: "[::1]", User: "u"}.normalize()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v6.URL(), "postgres://[::1]:5432/postgres?sslmode=prefer"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestConnectionsPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	got, err := ConnectionsPath()
	if want := filepath.Join(dir, ".pgview", "connections.json"); err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

func TestParseQueryTimeout(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"30s": 30 * time.Second, "5m": 5 * time.Minute, "90": 90 * time.Second, "0": 0, "0s": 0,
	} {
		if got, err := ParseQueryTimeout(in); err != nil || got != want {
			t.Errorf("ParseQueryTimeout(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "soon", "-5s", "-1", "10 parsecs"} {
		if got, err := ParseQueryTimeout(in); err == nil {
			t.Errorf("ParseQueryTimeout(%q) = %v, want an error", in, got)
		}
	}
}

func TestConnectionQueryTimeout(t *testing.T) {
	path := tempFile(t)
	c := staging()
	c.QueryTimeout = "soon"
	if err := AddConnection(path, c); err == nil {
		t.Error("invalid query timeout accepted")
	}
	c.QueryTimeout = " 10s "
	if err := AddConnection(path, c); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, path)[0].QueryTimeout; got != "10s" {
		t.Errorf("QueryTimeout = %q, want 10s", got)
	}
}
