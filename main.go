package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/sibasismukherjee/pgview/internal/config"
	"github.com/sibasismukherjee/pgview/internal/db"
	"github.com/sibasismukherjee/pgview/internal/tui"
)

var version = "0.7.0"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "add-connection" {
		os.Exit(addConnection(os.Args[2:], os.Stdout, os.Stderr))
	}

	proxyURL := flag.String("url", "", "PostgreSQL proxy/connection URL (host:port or postgres://host:port/dbname)")
	username := flag.String("username", "", "Database username")
	password := flag.String("password", "", "Database password (prompted if omitted)")
	dbname := flag.String("dbname", "postgres", "Database name")
	sslmode := flag.String("sslmode", "prefer", "SSL mode (disable|allow|prefer|require)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	dmlConfirm := flag.Int("dml-confirm", -999, "DML confirmation row threshold (0=disable, -1=always; overrides config.yml)")
	auditFlag := flag.Bool("audit", false, "Start session with audit logging pre-enabled")
	auditDir := flag.String("audit-dir", "", "Directory for audit and restore log files (overrides config.yml and PGVIEW_AUDIT_DIR)")
	queryTimeout := flag.String("query-timeout", "", "Limit per query, e.g. 30s or 5m (0=no limit; default 60s; overrides config.yml and saved connections)")
	flag.Parse()

	// Resolve config: config.yml < PGVIEW_AUDIT_DIR env < -audit-dir flag.
	cfg := tui.LoadConfig()
	if envDir := os.Getenv("PGVIEW_AUDIT_DIR"); envDir != "" {
		cfg.AuditDir = envDir
	}
	if *auditDir != "" {
		cfg.AuditDir = *auditDir
	}
	if *dmlConfirm != -999 {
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

	// Without connection details, pick a saved connection. The prompts below
	// remain for partial flags and for input piped from a script.
	if !connectionFlagSet(flag.CommandLine) && term.IsTerminal(int(os.Stdin.Fd())) {
		tui.Run(nil, version, cfg, auditEnabled)
		return
	}

	r := bufio.NewReader(os.Stdin)

	if *proxyURL == "" {
		fmt.Print("Connection URL (host:port or postgres://...): ")
		line, _ := r.ReadString('\n')
		*proxyURL = strings.TrimSpace(line)
	}
	if *username == "" {
		fmt.Print("Username: ")
		line, _ := r.ReadString('\n')
		*username = strings.TrimSpace(line)
	}
	// Prompt for dbname only when the URL is not a full DSN (no embedded database).
	if *dbname == "postgres" && !strings.HasPrefix(*proxyURL, "postgres://") && !strings.HasPrefix(*proxyURL, "postgresql://") {
		fmt.Print("Database [postgres]: ")
		line, _ := r.ReadString('\n')
		if name := strings.TrimSpace(line); name != "" {
			*dbname = name
		}
	}
	if *password == "" {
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
	tui.Run(client, version, cfg, auditEnabled)
}
