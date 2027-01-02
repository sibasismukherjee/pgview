package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sibasismukherjee/pgview/internal/config"
)

func writeConfigFile(t *testing.T, content string) (cleanup func()) {
	t.Helper()
	dir := t.TempDir()
	setTestHome(t, dir)
	cfgDir := filepath.Join(dir, ".pgview")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.yml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return func() {}
}

func mustLoadConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// A setting that cannot be used must not be replaced by another one silently.
func TestLoadConfigErrors(t *testing.T) {
	for content, want := range map[string]string{
		"query_timeout: soon\n":               "line 1: ",
		"\ndml_confirm_threshold: 1O\n":       `line 2: dml_confirm_threshold "1O" is not a whole number`,
		"dml_confirm_treshold: 5\n":           `unknown setting "dml_confirm_treshold"`,
		"sql_row_limit: -1\n":                 `sql_row_limit "-1" is not`,
		"some_other_key: 99\n":                "unknown setting",
		"dml_confirm_threshold 5\n":           "not in the form key: value",
		"dml_confirm_threshold:5\n":           "not in the form key: value",
		"audit_dir: /x\n  - dml: [unclosed\n": "line 2",
	} {
		writeConfigFile(t, content)
		if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", content, err, want)
		}
	}
}

func TestLoadConfigValues(t *testing.T) {
	writeConfigFile(t, "\ufeff---\n# comment\r\ndml_confirm_threshold: '-1' # always\r\nquery_timeout:\naudit_dir: \"/logs/a#b\"\nsql_row_limit: 0\n")
	if cfg := mustLoadConfig(t); cfg.DMLConfirmThreshold != -1 || cfg.QueryTimeout != time.Minute || cfg.AuditDir != "/logs/a#b" || cfg.RowLimit != 0 {
		t.Errorf("config = %+v", cfg)
	}
}

func TestLoadConfigDefault(t *testing.T) {
	dir := t.TempDir()
	setTestHome(t, dir)
	cfg := mustLoadConfig(t)
	if cfg.DMLConfirmThreshold != defaultConfirmThreshold {
		t.Errorf("DMLConfirmThreshold: got %d, want %d", cfg.DMLConfirmThreshold, defaultConfirmThreshold)
	}
	if cfg.AuditDir != "" {
		t.Errorf("AuditDir: got %q, want empty", cfg.AuditDir)
	}
}

func TestLoadConfigCustomThreshold(t *testing.T) {
	writeConfigFile(t, "dml_confirm_threshold: 100\n")
	if got := mustLoadConfig(t).DMLConfirmThreshold; got != 100 {
		t.Errorf("got %d, want 100", got)
	}
}

func TestLoadConfigDisabled(t *testing.T) {
	writeConfigFile(t, "dml_confirm_threshold: 0\n")
	if got := mustLoadConfig(t).DMLConfirmThreshold; got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestLoadConfigAlwaysConfirm(t *testing.T) {
	writeConfigFile(t, "dml_confirm_threshold: -1\n")
	if got := mustLoadConfig(t).DMLConfirmThreshold; got != -1 {
		t.Errorf("got %d, want -1", got)
	}
}

func TestLoadConfigInlineComment(t *testing.T) {
	writeConfigFile(t, "dml_confirm_threshold: 25 # rows\n")
	if got := mustLoadConfig(t).DMLConfirmThreshold; got != 25 {
		t.Errorf("got %d, want 25", got)
	}
}

func TestLoadConfigMissingKey(t *testing.T) {
	writeConfigFile(t, "# just a comment\nquery_timeout: 5s\n")
	if got := mustLoadConfig(t).DMLConfirmThreshold; got != defaultConfirmThreshold {
		t.Errorf("got %d, want %d", got, defaultConfirmThreshold)
	}
}

func TestLoadConfigAuditDir(t *testing.T) {
	writeConfigFile(t, "audit_dir: /var/log/pgview\n")
	if got := mustLoadConfig(t).AuditDir; got != "/var/log/pgview" {
		t.Errorf("got %q, want /var/log/pgview", got)
	}
}

func TestLoadConfigAuditDirTilde(t *testing.T) {
	writeConfigFile(t, "audit_dir: ~/audit-logs\n")
	// The home directory was set by writeConfigFile; resolve it the same way LoadConfig does.
	home, _ := os.UserHomeDir()
	cfg := mustLoadConfig(t)
	want := filepath.Join(home, "audit-logs")
	if cfg.AuditDir != want {
		t.Errorf("got %q, want %q", cfg.AuditDir, want)
	}
}

func TestLoadConfigAuditDirInlineComment(t *testing.T) {
	writeConfigFile(t, "audit_dir: /tmp/pgview-logs # custom path\n")
	if got := mustLoadConfig(t).AuditDir; got != "/tmp/pgview-logs" {
		t.Errorf("got %q, want /tmp/pgview-logs", got)
	}
}

func TestLoadConfigQueryTimeout(t *testing.T) {
	for content, want := range map[string]time.Duration{
		"":                              time.Minute,
		"query_timeout: 5m # reports\n": 5 * time.Minute,
		"query_timeout: 90\n":           90 * time.Second,
		"query_timeout: 0\n":            0,
	} {
		writeConfigFile(t, content)
		if got := mustLoadConfig(t).QueryTimeout; got != want {
			t.Errorf("%q: got %v, want %v", content, got, want)
		}
	}
}

func TestQueryTimeoutPrecedence(t *testing.T) {
	plain, strict, off := config.Connection{}, config.Connection{QueryTimeout: "10s"}, config.Connection{QueryTimeout: "0"}
	cfg := Config{QueryTimeout: time.Minute}
	flag := Config{QueryTimeout: 5 * time.Minute, QueryTimeoutFixed: true}
	for _, tc := range []struct {
		name string
		cfg  Config
		conn config.Connection
		want time.Duration
	}{
		{"config.yml", cfg, plain, time.Minute},
		{"connection over config.yml", cfg, strict, 10 * time.Second},
		{"connection without limit", cfg, off, 0},
		{"flag over connection", flag, strict, 5 * time.Minute},
	} {
		if got := tc.cfg.queryTimeoutFor(tc.conn); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
