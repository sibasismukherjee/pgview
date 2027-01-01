package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/sibasismukherjee/pgview/internal/config"
)

// addConnection implements "pgview add-connection" and returns the exit code.
func addConnection(args []string, stdout, stderr io.Writer) int {
	var c config.Connection
	fs := flag.NewFlagSet("add-connection", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&c.Name, "name", "", "Connection name (required)")
	fs.StringVar(&c.Host, "host", "", "Database host (required)")
	fs.IntVar(&c.Port, "port", config.DefaultPort, "Database port")
	fs.StringVar(&c.DBName, "dbname", config.DefaultDBName, "Database name")
	fs.StringVar(&c.User, "user", "", "Database user (required)")
	fs.StringVar(&c.SSLMode, "sslmode", config.DefaultSSLMode, "SSL mode ("+strings.Join(config.SSLModes, "|")+")")
	fs.StringVar(&c.QueryTimeout, "query-timeout", "", "Limit per query, e.g. 30s or 5m (0 = no limit; default: query_timeout in config.yml, or 60s)")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: pgview add-connection --name NAME --host HOST --user USER [options]")
		_, _ = fmt.Fprintln(stderr, "Saves a connection profile. Passwords are never saved; pgview asks when connecting.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "error: unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	path, err := config.ConnectionsPath()
	if flagSet(fs, "port") && c.Port == 0 {
		err = config.ErrPortZero
	}
	if err == nil {
		err = config.AddConnection(path, c)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Saved connection %q to %s\n", strings.TrimSpace(c.Name), path)
	return 0
}

// flagSet reports whether any of the named flags was given on the command line.
func flagSet(fs *flag.FlagSet, names ...string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || slices.Contains(names, f.Name) })
	return set
}
