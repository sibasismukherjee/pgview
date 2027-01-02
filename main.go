package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/sibasismukherjee/pgview/internal/audit"
	"github.com/sibasismukherjee/pgview/internal/config"
	"github.com/sibasismukherjee/pgview/internal/db"
	"github.com/sibasismukherjee/pgview/internal/tui"
)

var version = "0.9.0"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "add-connection" {
		os.Exit(addConnection(os.Args[2:], os.Stdout, os.Stderr))
	}

	proxyURL := flag.String("url", "", "PostgreSQL proxy/connection URL (host:port or postgres://host:port/dbname)")
	username := flag.String("username", "", "Database username")
	password := flag.String("password", "", "Database password (prompted if omitted)")
	dbname := flag.String("dbname", "", "Database name (default postgres, or the one in the URL)")
	sslmode := flag.String("sslmode", "", "SSL mode ("+strings.Join(config.SSLModes, "|")+"; default prefer, or the one in the URL)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	dmlConfirm := flag.Int("dml-confirm", tui.DefaultConfig().DMLConfirmThreshold, "Ask before a write changes more than this number of rows (0=never, -1=always; overrides config.yml)")
	auditFlag := flag.Bool("audit", false, "Start session with audit logging pre-enabled")
	auditDir := flag.String("audit-dir", "", "Directory for audit and restore log files (overrides config.yml and PGVIEW_AUDIT_DIR)")
	queryTimeout := flag.String("query-timeout", "", "Limit per query, e.g. 30s or 5m (0=no limit; default 60s; overrides config.yml and saved connections)")
	flag.Usage = func() { usage(flag.CommandLine) }
	flag.Parse()

	// Resolve config: config.yml < PGVIEW_AUDIT_DIR env < -audit-dir flag.
	cfg, err := tui.LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}
	if envDir := os.Getenv("PGVIEW_AUDIT_DIR"); envDir != "" {
		cfg.AuditDir = envDir
	}
	if *auditDir != "" {
		cfg.AuditDir = *auditDir
	}
	if flagSet(flag.CommandLine, "dml-confirm") {
		cfg.DMLConfirmThreshold = *dmlConfirm
	}

	if *queryTimeout != "" {
		limit, err := config.ParseQueryTimeout(*queryTimeout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(2)
		}
		cfg.QueryTimeout, cfg.QueryTimeoutFixed = limit, true
	}

	// Audit mode: -audit flag or PGVIEW_AUDIT=1 env var.
	auditEnabled := *auditFlag || os.Getenv("PGVIEW_AUDIT") == "1"

	if *showVersion {
		fmt.Printf("pgview %s\n", version)
		os.Exit(0)
	}

	if auditEnabled {
		// Without a log, the user would believe that changes can be undone.
		if err := audit.CheckDir(cfg.AuditDir); err != nil {
			fmt.Fprintf(os.Stderr, "error: audit mode is on, but its files cannot be created: %v\n", err)
			os.Exit(1)
		}
	}

	// Without connection details, pick a saved connection. The prompts below
	// remain for partial flags and for input piped from a script.
	if !flagSet(flag.CommandLine, "url", "username", "password", "dbname", "sslmode") && term.IsTerminal(int(os.Stdin.Fd())) {
		run(nil, cfg, auditEnabled)
		return
	}

	r := bufio.NewReader(os.Stdin)

	if *proxyURL == "" {
		fmt.Print("Connection URL (host:port or postgres://...): ")
		line, _ := r.ReadString('\n')
		*proxyURL = strings.TrimSpace(line)
	}
	needs := db.Missing(*proxyURL, *username, *password, *dbname)
	if needs.User {
		fmt.Print("Username: ")
		line, _ := r.ReadString('\n')
		*username = strings.TrimSpace(line)
	}
	if needs.DBName {
		fmt.Print("Database [postgres]: ")
		line, _ := r.ReadString('\n')
		if *dbname = strings.TrimSpace(line); *dbname == "" {
			*dbname = config.DefaultDBName
		}
	}
	if needs.Password {
		fmt.Print("Password: ")
		pw, err := term.ReadPassword(int(os.Stdin.Fd()))
		if err != nil {
			line, _ := r.ReadString('\n')
			*password = strings.TrimSpace(line)
		} else {
			*password = string(pw)
		}
		fmt.Println()
	}

	client, err := db.Connect(*proxyURL, *username, *password, *dbname, *sslmode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: connection failed: %v\n", err)
		os.Exit(1)
	}
	run(client, cfg, auditEnabled)
}

// run starts the UI and ends the program with an error if it cannot go on.
func run(client *db.Client, cfg tui.Config, auditEnabled bool) {
	if err := tui.Run(client, version, cfg, auditEnabled); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// usage prints the help text of the command line.
func usage(flags *flag.FlagSet) {
	_, _ = fmt.Fprint(flags.Output(), `Usage:
  pgview [flags]                  open a database, or pick a saved connection
  pgview add-connection [flags]   save a connection (see pgview add-connection -help)

Flags:
`)
	flags.PrintDefaults()
}
