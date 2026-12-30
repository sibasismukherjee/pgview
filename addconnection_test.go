package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sibasismukherjee/pgview/internal/config"
)

func runAdd(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = addConnection(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestAddConnectionCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, ".pgview", "connections.json")

	code, stdout, stderr := runAdd(t, "--name", "staging", "--host", "db.example.com", "--user", "alice")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "staging") || !strings.Contains(stdout, path) {
		t.Errorf("stdout = %q, want the name and the path", stdout)
	}
	conns, err := config.LoadConnections(path)
	want := config.Connection{Name: "staging", Host: "db.example.com", Port: 5432, DBName: "postgres", User: "alice", SSLMode: "prefer"}
	if err != nil || len(conns) != 1 || conns[0] != want {
		t.Errorf("saved %+v, %v; want %+v", conns, err, want)
	}

	if code, _, stderr := runAdd(t, "--name", "staging", "--host", "h", "--user", "u"); code != 1 || !strings.Contains(stderr, "already exists") {
		t.Errorf("duplicate: exit %d, stderr %q", code, stderr)
	}
}

func TestAddConnectionCommand_Errors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	tests := map[string]struct {
		args []string
		code int
		want string
	}{
		"missing host":  {[]string{"--name", "a", "--user", "u"}, 1, "host is required"},
		"no password":   {[]string{"--name", "a", "--host", "h", "--user", "u", "--password", "x"}, 2, "-password"},
		"stray operand": {[]string{"--name", "a", "--host", "h", "--user", "u", "extra"}, 2, "unexpected argument"},
		"help":          {[]string{"--help"}, 0, "Usage: pgview add-connection"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := runAdd(t, tc.args...)
			if code != tc.code || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, stderr %q; want exit %d and %q", code, stderr, tc.code, tc.want)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(home, ".pgview")); !os.IsNotExist(err) {
		t.Error("failed commands must not create files")
	}
}

func TestConnectionFlagSet(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"-audit"}, false},
		{[]string{"-url", "localhost"}, true},
		{[]string{"-username", "alice"}, true},
		{[]string{"-dbname", "postgres"}, true}, // explicit, even if it is the default
	}
	for _, tc := range tests {
		fs := flag.NewFlagSet("pgview", flag.ContinueOnError)
		for _, name := range []string{"url", "username", "password", "sslmode"} {
			fs.String(name, "", "")
		}
		fs.String("dbname", "postgres", "")
		fs.Bool("audit", false, "")
		if err := fs.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		if got := connectionFlagSet(fs); got != tc.want {
			t.Errorf("connectionFlagSet(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
