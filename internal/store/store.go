// Package store persists the configured boards and their login sessions.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Cookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Site struct {
	URL      string `json:"url"`
	Username string `json:"username,omitempty"`
	// Headers are the browser's own request headers captured during login,
	// replayed so the board sees the same client it created the session for.
	Headers     map[string]string `json:"headers,omitempty"`
	HeaderOrder []string          `json:"header_order,omitempty"`
	Cookies     []Cookie          `json:"cookies,omitempty"`
}

type Config struct {
	Default string           `json:"default,omitempty"`
	Sites   map[string]*Site `json:"sites"`
}

func Path() (string, error) {
	if p := os.Getenv("FORUM_MCP_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "forum-mcp", "config.json"), nil
}

func Load() (*Config, error) {
	cfg := &Config{Sites: map[string]*Site{}}
	path, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.Sites == nil {
		cfg.Sites = map[string]*Site{}
	}
	return cfg, nil
}

// Save writes the config atomically; it holds session cookies, so it is owner-only.
func (c *Config) Save() error {
	path, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// NormalizeURL turns anything a user might paste (a bare host, a link to
// index.php or to a topic) into the board's base URL with a trailing slash.
func NormalizeURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty board URL")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("not a board URL: %s", raw)
	}
	p := u.Path
	if i := strings.LastIndex(p, "/"); i >= 0 && strings.Contains(p[i:], ".") {
		p = p[:i]
	}
	u.Path = strings.TrimRight(p, "/") + "/"
	u.RawQuery, u.Fragment, u.User = "", "", nil
	u.Host = strings.ToLower(u.Host)
	return u, nil
}

// Key is the name a board is stored and referred to by, e.g. "d2mods.info/forum".
func Key(u *url.URL) string {
	return strings.TrimRight(u.Host+u.Path, "/")
}

func (c *Config) Keys() []string {
	keys := make([]string, 0, len(c.Sites))
	for k := range c.Sites {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Put adds or replaces a board and makes it the default when there is none.
func (c *Config) Put(u *url.URL, s *Site) string {
	key := Key(u)
	s.URL = u.String()
	c.Sites[key] = s
	if c.Default == "" {
		c.Default = key
	}
	return key
}

// Resolve finds a configured board by key, host or unambiguous substring.
// An empty name selects the default board.
func (c *Config) Resolve(name string) (string, *Site, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		if s, ok := c.Sites[c.Default]; ok {
			return c.Default, s, nil
		}
		if len(c.Sites) == 1 {
			for k, s := range c.Sites {
				return k, s, nil
			}
		}
		return "", nil, errors.New("no default board configured; pass a board URL as site")
	}
	if u, err := NormalizeURL(name); err == nil {
		if s, ok := c.Sites[Key(u)]; ok {
			return Key(u), s, nil
		}
	}
	var match []string
	for _, k := range c.Keys() {
		if strings.Contains(k, strings.ToLower(name)) {
			match = append(match, k)
		}
	}
	switch len(match) {
	case 1:
		return match[0], c.Sites[match[0]], nil
	case 0:
		return "", nil, fmt.Errorf("board %q is not configured", name)
	}
	return "", nil, fmt.Errorf("board %q is ambiguous: %s", name, strings.Join(match, ", "))
}

// DiskSession shares a board's cookies with other processes through the
// config file.
type DiskSession struct{ key string }

// Session returns the saved cookies of the board registered under key.
func Session(key string) DiskSession {
	return DiskSession{key}
}

func (d DiskSession) Load() []Cookie {
	cfg, err := Load()
	if err != nil || cfg.Sites[d.key] == nil {
		return nil
	}
	return cfg.Sites[d.key].Cookies
}

func (d DiskSession) Save(cookies []Cookie) {
	cfg, err := Load()
	if err != nil || cfg.Sites[d.key] == nil {
		return
	}
	cfg.Sites[d.key].Cookies = cookies
	cfg.Save()
}
