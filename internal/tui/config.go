package tui

import (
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

	QueryTimeout time.Duration // limit per statement; 0 = none
	// QueryTimeoutFixed makes QueryTimeout win over the setting of a saved
	// connection (-query-timeout flag).
	QueryTimeoutFixed bool
}

// LoadConfig reads ~/.pgview/config.yml and returns the resolved Config.
// Any key absent from the file retains its default value.
//
// Supported keys:
//
//	dml_confirm_threshold: <int>        (default 50)
//	audit_dir: <path>                   (default ~/.pgview/sessions/)
//	query_timeout: <duration>           (default 60s; 0 = no limit)
func LoadConfig() Config {
	cfg := Config{DMLConfirmThreshold: defaultConfirmThreshold, QueryTimeout: config.DefaultQueryTimeout}

	home, err := os.UserHomeDir()
	if err != nil {
		return cfg
	}
	data, err := os.ReadFile(filepath.Join(home, ".pgview", "config.yml"))
	if err != nil {
		return cfg
	}

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)

		if after, ok := strings.CutPrefix(line, "dml_confirm_threshold:"); ok {
			val := stripComment(after)
			if n, err := strconv.Atoi(val); err == nil {
				cfg.DMLConfirmThreshold = n
			}
			continue
		}

		if after, ok := strings.CutPrefix(line, "query_timeout:"); ok {
			if d, err := config.ParseQueryTimeout(stripComment(after)); err == nil {
				cfg.QueryTimeout = d
			}
			continue
		}

		if after, ok := strings.CutPrefix(line, "audit_dir:"); ok {
			val := stripComment(after)
			if val != "" {
				// Expand ~ at the start.
				if strings.HasPrefix(val, "~/") {
					val = filepath.Join(home, val[2:])
				}
				cfg.AuditDir = val
			}
			continue
		}
	}
	return cfg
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

func stripComment(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}
