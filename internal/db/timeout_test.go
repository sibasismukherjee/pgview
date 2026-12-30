package db

import (
	"strings"
	"testing"
	"time"
)

func TestFormatTimeout(t *testing.T) {
	for d, want := range map[time.Duration]string{
		500 * time.Millisecond: "500ms",
		30 * time.Second:       "30s",
		time.Minute:            "1m",
		90 * time.Second:       "1m30s",
		10 * time.Minute:       "10m",
		time.Hour:              "1h",
		70 * time.Minute:       "1h10m",
	} {
		if got := FormatTimeout(d); got != want {
			t.Errorf("FormatTimeout(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestTimeoutError_Message(t *testing.T) {
	if msg := (&TimeoutError{Limit: time.Minute}).Error(); !strings.Contains(msg, "(1m)") || !strings.Contains(msg, "query_timeout") {
		t.Errorf("message must name the limit and the setting: %s", msg)
	}
	if msg := (&TimeoutError{Limit: time.Minute, ConnClosed: true}).Error(); !strings.Contains(msg, "may still have been applied") {
		t.Errorf("message must say that the outcome is unknown: %s", msg)
	}
}
