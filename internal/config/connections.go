// Package config persists user-managed pgview settings.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Defaults applied to fields left empty in a connection profile.
const (
	DefaultPort    = 5432
	DefaultDBName  = "postgres"
	DefaultSSLMode = "prefer"
)

// DefaultQueryTimeout limits each statement unless configured otherwise.
const DefaultQueryTimeout = 60 * time.Second

// ParseQueryTimeout parses a duration such as "30s" or "5m". A plain number is
// taken as seconds, and 0 means no limit.
func ParseQueryTimeout(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	d, err := time.ParseDuration(s)
	if err != nil {
		d, err = time.ParseDuration(s + "s")
	}
	if err != nil || d < 0 {
		return 0, fmt.Errorf("query timeout %q is not a duration like 30s or 5m (0 = no limit)", s)
	}
	return d, nil
}

// ErrPortZero reports an explicit port 0. In a profile, 0 stands for the default.
var ErrPortZero = errors.New("port 0 is out of range (1-65535)")

// SSLModes lists the accepted sslmode values, weakest first.
var SSLModes = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}

// Connection is a named connection profile. It deliberately has no password
// field: passwords are asked for on every connect and never written to disk.
type Connection struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	DBName  string `json:"dbname"`
	User    string `json:"user"`
	SSLMode string `json:"sslmode"`
	// QueryTimeout is in ParseQueryTimeout format. Empty means the default.
	QueryTimeout string `json:"query_timeout,omitempty"`
}

// connectionsFile is the on-disk layout of connections.json.
type connectionsFile struct {
	Connections []Connection `json:"connections"`
}

// ConnectionsPath returns the default location, ~/.pgview/connections.json.
func ConnectionsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pgview", "connections.json"), nil
}

// URL returns the profile as a postgres:// URL without credentials.
func (c Connection) URL() string {
	u := url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:     "/" + c.DBName,
		RawQuery: url.Values{"sslmode": {c.SSLMode}}.Encode(),
	}
	return u.String()
}

// normalize trims whitespace, applies defaults, and validates the profile.
func (c Connection) normalize() (Connection, error) {
	c.Name = strings.TrimSpace(c.Name)
	c.Host = strings.TrimSpace(c.Host)
	c.DBName = strings.TrimSpace(c.DBName)
	c.User = strings.TrimSpace(c.User)
	c.SSLMode = strings.TrimSpace(c.SSLMode)
	c.QueryTimeout = strings.TrimSpace(c.QueryTimeout)

	// Accept a bracketed IPv6 literal; URL adds the brackets back.
	if strings.HasPrefix(c.Host, "[") && strings.HasSuffix(c.Host, "]") {
		c.Host = c.Host[1 : len(c.Host)-1]
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.DBName == "" {
		c.DBName = DefaultDBName
	}
	if c.SSLMode == "" {
		c.SSLMode = DefaultSSLMode
	}

	switch {
	case c.Name == "":
		return c, errors.New("name is required")
	case strings.ContainsFunc(c.Name, unicode.IsControl):
		return c, errors.New("name must not contain control characters")
	case c.Host == "":
		return c, errors.New("host is required")
	case strings.ContainsAny(c.Host, "/@?#[] "):
		// Also keeps a pasted postgres://user:secret@host URL off the disk.
		return c, errors.New("host must be a plain host name or IP address, not a URL")
	case strings.Contains(c.Host, ":") && net.ParseIP(c.Host) == nil:
		return c, errors.New("host must not include a port; set the port separately")
	case c.Port < 1 || c.Port > 65535:
		return c, fmt.Errorf("port %d is out of range (1-65535)", c.Port)
	case c.User == "":
		return c, errors.New("user is required")
	case !slices.Contains(SSLModes, c.SSLMode):
		return c, fmt.Errorf("sslmode %q is not one of %s", c.SSLMode, strings.Join(SSLModes, ", "))
	}
	if c.QueryTimeout != "" {
		if _, err := ParseQueryTimeout(c.QueryTimeout); err != nil {
			return c, err
		}
	}
	return c, nil
}

// LoadConnections reads all profiles from path. A missing file is an empty list.
func LoadConnections(path string) ([]Connection, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file connectionsFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, c := range file.Connections {
		c, err := c.normalize()
		if err != nil {
			return nil, fmt.Errorf("%s: connection %d (%q): %w", path, i+1, c.Name, err)
		}
		if indexByName(file.Connections[:i], c.Name) >= 0 {
			return nil, fmt.Errorf("%s: duplicate connection name %q", path, c.Name)
		}
		file.Connections[i] = c
	}
	return file.Connections, nil
}

// AddConnection appends a profile. The name must not be in use.
func AddConnection(path string, c Connection) error {
	return modify(path, func(conns []Connection) ([]Connection, error) {
		c, err := c.normalize()
		if err != nil {
			return nil, err
		}
		if indexByName(conns, c.Name) >= 0 {
			return nil, fmt.Errorf("a connection named %q already exists", c.Name)
		}
		return append(conns, c), nil
	})
}

// UpdateConnection replaces the profile called name, which c may rename.
func UpdateConnection(path, name string, c Connection) error {
	return modify(path, func(conns []Connection) ([]Connection, error) {
		c, err := c.normalize()
		if err != nil {
			return nil, err
		}
		i := indexByName(conns, name)
		if i < 0 {
			return nil, fmt.Errorf("no connection named %q", name)
		}
		if j := indexByName(conns, c.Name); j >= 0 && j != i {
			return nil, fmt.Errorf("a connection named %q already exists", c.Name)
		}
		conns[i] = c
		return conns, nil
	})
}

// DeleteConnection removes the profile called name.
func DeleteConnection(path, name string) error {
	return modify(path, func(conns []Connection) ([]Connection, error) {
		i := indexByName(conns, name)
		if i < 0 {
			return nil, fmt.Errorf("no connection named %q", name)
		}
		return slices.Delete(conns, i, i+1), nil
	})
}

func indexByName(conns []Connection, name string) int {
	return slices.IndexFunc(conns, func(c Connection) bool { return c.Name == name })
}

// modify re-reads the file before each change so that profiles added by another
// pgview process are kept, and never overwrites a file it could not parse.
func modify(path string, change func([]Connection) ([]Connection, error)) error {
	conns, err := LoadConnections(path)
	if err != nil {
		return err
	}
	if conns, err = change(conns); err != nil {
		return err
	}
	if conns == nil {
		conns = []Connection{}
	}
	return writeJSON(path, connectionsFile{Connections: conns})
}

// writeJSON writes to a temporary file and renames it, so that an interrupted
// write cannot truncate the existing file.
func writeJSON(path string, v any) (err error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	// Write through a symlink (dotfile managers) instead of replacing it.
	if target, linkErr := filepath.EvalSymlinks(path); linkErr == nil {
		path = target
	}
	mode := fs.FileMode(0o600)
	if info, statErr := os.Stat(path); statErr == nil {
		// Renaming would replace a file that must not be written.
		if mode = info.Mode().Perm(); mode&0o200 == 0 {
			return fmt.Errorf("%s is write-protected, nothing was saved", path)
		}
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_ = f.Close()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".pgview-*.json") // created with mode 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	_, err = tmp.Write(append(data, '\n'))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
