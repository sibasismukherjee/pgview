package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sibasismukherjee/pgview/internal/config"
)

// Config holds the values read from ~/.pgview/config.yml, with defaults applied.
type Config struct {
	DMLConfirmThreshold int    // 0=disable, -1=always confirm, >0=row threshold
	AuditDir            string // directory for audit and restore logs; "" = default

	RowLimit     int           // rows that the SQL editor loads per result; 0 = all
	QueryTimeout time.Duration // limit per statement; 0 = none
	// QueryTimeoutFixed makes QueryTimeout win over the setting of a saved
	// connection (-query-timeout flag).
	QueryTimeoutFixed bool
}

// DefaultConfig returns the settings without a configuration file.
func DefaultConfig() Config {
	return Config{DMLConfirmThreshold: defaultConfirmThreshold, RowLimit: defaultRowLimit, QueryTimeout: config.DefaultQueryTimeout}
}

// defaultRowLimit keeps a SELECT of a large table from filling the memory.
const defaultRowLimit = 10_000

// LoadConfig reads ~/.pgview/config.yml and returns the resolved Config.
// Any key absent from the file retains its default value. A line that cannot be
// used is an error: ignoring it would silently run with another setting.
//
// Supported keys:
//
//	dml_confirm_threshold: <int>        (default 50)
//	audit_dir: <path>                   (default ~/.pgview/sessions/)
//	query_timeout: <duration>           (default 60s; 0 = no limit)
//	sql_row_limit: <int>                (default 10000; 0 = no limit)
func LoadConfig() (Config, error) {
	cfg := DefaultConfig()

	home, err := os.UserHomeDir()
	if err != nil {
		return cfg, nil
	}
	path := filepath.Join(home, ".pgview", "config.yml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	for i, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		if err := cfg.setLine(line, home); err != nil {
			return cfg, fmt.Errorf("%s, line %d: %w", path, i+1, err)
		}
	}
	return cfg, nil
}

// setLine applies one line of the configuration file.
func (cfg *Config) setLine(line, home string) error {
	text := strings.TrimSpace(stripComment(line))
	if text == "" || text == "---" || text == "..." {
		return nil
	}
	key, val, ok := strings.Cut(text, ":")
	if !ok || val != "" && val[0] != ' ' && val[0] != '\t' {
		return fmt.Errorf("%q is not in the form key: value", text)
	}
	val = strings.TrimSpace(val)
	if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
		val = val[1 : len(val)-1]
	}
	switch key {
	case "dml_confirm_threshold", "query_timeout", "audit_dir", "sql_row_limit":
	default:
		return fmt.Errorf("unknown setting %q (known: dml_confirm_threshold, query_timeout, audit_dir, sql_row_limit)", key)
	}
	if val == "" {
		return nil // keeps the default
	}
	var err error
	switch key {
	case "dml_confirm_threshold":
		if cfg.DMLConfirmThreshold, err = strconv.Atoi(val); err != nil {
			return fmt.Errorf("dml_confirm_threshold %q is not a whole number", val)
		}
	case "query_timeout":
		if cfg.QueryTimeout, err = config.ParseQueryTimeout(val); err != nil {
			return err
		}
	case "sql_row_limit":
		if cfg.RowLimit, err = strconv.Atoi(val); err != nil || cfg.RowLimit < 0 {
			return fmt.Errorf("sql_row_limit %q is not a whole number of 0 or more", val)
		}
	case "audit_dir":
		if strings.HasPrefix(val, "~/") { // expand ~ at the start
			val = filepath.Join(home, val[2:])
		}
		cfg.AuditDir = val
	}
	return nil
}

// queryTimeoutFor returns the limit for a saved connection.
func (cfg Config) queryTimeoutFor(c config.Connection) time.Duration {
	if !cfg.QueryTimeoutFixed && c.QueryTimeout != "" {
		if d, err := config.ParseQueryTimeout(c.QueryTimeout); err == nil {
			return d
		}
	}
	return cfg.QueryTimeout
}

// stripComment removes a comment. As in YAML, # only starts one at the beginning
// or after a space.
func stripComment(s string) string {
	for i := range len(s) {
		if s[i] == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return s[:i]
		}
	}
	return s
}
