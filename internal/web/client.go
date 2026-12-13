// Package web is the HTTP side every board implementation shares: one
// logged-in or guest session against one board, with polite pacing, a small
// cache and cookies that survive across server processes.
package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/jaenster/forum-mcp/internal/browser"
	"github.com/jaenster/forum-mcp/internal/store"
)

const (
	minInterval  = time.Second
	cacheTTL     = time.Minute
	cacheSize    = 64
	maxRedirects = 5
)

// SessionStore lets a client share its cookies with other processes: Load
// returns the latest saved ones, Save persists what the board changed.
type SessionStore interface {
	Load() []store.Cookie
	Save([]store.Cookie)
}

// Dialect is what the client needs to know about the forum software.
type Dialect struct {
	// HasLogin reports whether cookies claim a registered user.
	HasLogin func([]store.Cookie) bool
	// LoggedIn reports whether a page was rendered for a registered user.
	LoggedIn func(*goquery.Document) bool
	// Check turns the software's error pages, and pages that are not its
	// own, into errors.
	Check func(status int, doc *goquery.Document) error
	// BrowserOnly marks software whose boards turn away anything that is
	// not a browser, so guests present a stock one from the first request.
	BrowserOnly bool
}

type Client struct {
	base      *url.URL
	dialect   Dialect
	transport browser.Transport
	// headers and order are the browser's own, captured at login.
	headers map[string]string
	order   []string
	session SessionStore

	mu      sync.Mutex
	last    time.Time
	referer string
	values  map[string]string // cookies by name
	saved   []store.Cookie
	cache   map[string]cached
	expired bool
}

type cached struct {
	body []byte
	at   time.Time
}

// New returns a client for the board at base. A site without cookies is
// browsed as a guest; session may be nil when nothing needs persisting.
func New(base *url.URL, site *store.Site, session SessionStore, dialect Dialect) *Client {
	c := &Client{base: base, dialect: dialect, session: session, cache: map[string]cached{}}
	if site == nil {
		site = &store.Site{}
	}
	c.headers, c.order = site.Headers, site.HeaderOrder
	if dialect.BrowserOnly && c.headers["User-Agent"] == "" {
		c.headers, c.order = browser.StockHeaders(), nil
	}
	c.transport = browser.NewTransport(c.headers["User-Agent"])
	c.setCookies(site.Cookies)
	return c
}

func (c *Client) Base() *url.URL {
	return c.base
}

// Transport describes the kind of client the board sees.
func (c *Client) Transport() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.transport.Describe()
}

// Expired reports whether a saved login was rejected by the board, leaving
// the client browsing as a guest.
func (c *Client) Expired() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.expired
}

// Cookies are kept as one value per name. A real jar keys on domain and path
// as well, so a restored cookie and the board's refreshed copy of it would
// both be sent.
func (c *Client) setCookies(cookies []store.Cookie) {
	c.values = map[string]string{}
	for _, ck := range cookies {
		c.values[ck.Name] = ck.Value
	}
	c.saved = cookies
}

func (c *Client) cookies() []store.Cookie {
	out := make([]store.Cookie, 0, len(c.values))
	for name, value := range c.values {
		out = append(out, store.Cookie{Name: name, Value: value})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func (c *Client) cookieHeader() string {
	pairs := make([]string, 0, len(c.values))
	for _, ck := range c.cookies() {
		pairs = append(pairs, ck.Name+"="+ck.Value)
	}
	return strings.Join(pairs, "; ")
}

func (c *Client) storeCookies(header http.Header) {
	for _, ck := range (&http.Response{Header: header}).Cookies() {
		if ck.MaxAge < 0 || ck.Value == "" || (!ck.Expires.IsZero() && ck.Expires.Before(time.Now())) {
			delete(c.values, ck.Name)
			continue
		}
		c.values[ck.Name] = ck.Value
	}
}

func sameCookies(a, b []store.Cookie) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]string{}
	for _, ck := range a {
		m[ck.Name] = ck.Value
	}
	for _, ck := range b {
		if v, ok := m[ck.Name]; !ok || v != ck.Value {
			return false
		}
	}
	return true
}

// Get fetches and parses a board page, serialising and spacing out requests
// so an eager caller cannot hammer the board.
func (c *Client) Get(ctx context.Context, target string) (*goquery.Document, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if hit, ok := c.cache[target]; ok && time.Since(hit.at) < cacheTTL {
		return goquery.NewDocumentFromReader(bytes.NewReader(hit.body))
	}

	resp, doc, err := c.fetch(ctx, target)
	if err != nil {
		return nil, err
	}

	// Another process may have renewed the session since we loaded it; pick
	// up its cookies before concluding the login is gone.
	hasLogin, loggedIn := c.dialect.HasLogin, c.dialect.LoggedIn
	if hasLogin(c.saved) && !loggedIn(doc) {
		recovered := false
		if c.session != nil {
			if fresh := c.session.Load(); hasLogin(fresh) && !sameCookies(fresh, c.saved) {
				c.setCookies(fresh)
				if resp, doc, err = c.fetch(ctx, target); err != nil {
					return nil, err
				}
				recovered = loggedIn(doc)
			}
		}
		c.expired = !recovered
	}

	c.persist()

	if err := c.dialect.Check(resp.Status, doc); err != nil {
		return nil, err
	}

	if len(c.cache) >= cacheSize {
		clear(c.cache)
	}
	c.cache[target] = cached{body: resp.Body, at: time.Now()}
	return doc, nil
}

// Raw fetches a page without interpreting it, for inspecting boards whose
// software is not supported yet.
func (c *Client) Raw(ctx context.Context, target string) (int, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	resp, _, err := c.fetch(ctx, target)
	if err != nil {
		return 0, nil, err
	}
	c.persist()
	return resp.Status, resp.Body, nil
}

// persist saves cookies the board changed, for guests as much as for
// logged-in users: a visitor who returns without them looks new every time,
// which bot protection counts against them.
func (c *Client) persist() {
	now := c.cookies()
	// A guest session replacing a rejected login is not worth keeping; the
	// stale login stays on disk until the user logs in again.
	if c.expired || sameCookies(now, c.saved) {
		return
	}
	c.saved = now
	if c.session != nil {
		c.session.Save(now)
	}
}

func (c *Client) fetch(ctx context.Context, target string) (*browser.Response, *goquery.Document, error) {
	resp, err := c.navigate(ctx, target)
	if err != nil {
		return nil, nil, err
	}
	// Some boards challenge anything that is not a browser. A guest has no
	// browser of their own to match, so they get a stock one.
	if challenged(resp) && c.headers["User-Agent"] == "" {
		c.headers, c.order = browser.StockHeaders(), nil
		c.transport = browser.NewTransport(c.headers["User-Agent"])
		// Cookies handed out with the challenge mark the plain client.
		c.setCookies(nil)
		c.referer = ""
		if resp, err = c.navigate(ctx, target); err != nil {
			return nil, nil, err
		}
	}
	if challenged(resp) {
		return nil, nil, fmt.Errorf("%s is behind a Cloudflare challenge that only a browser can pass", c.base.Host)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(resp.Body))
	if err != nil {
		return nil, nil, err
	}
	return resp, doc, nil
}

func challenged(resp *browser.Response) bool {
	return resp.Header.Get("Cf-Mitigated") == "challenge"
}

// navigate requests a page like a browser following a link from the
// previous one, following redirects within the board.
func (c *Client) navigate(ctx context.Context, target string) (*browser.Response, error) {
	if wait := minInterval - time.Since(c.last); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer func() { c.last = time.Now() }()
	defer func() { c.referer = target }()

	for hop, next := 0, target; ; hop++ {
		resp, err := c.transport.Get(ctx, next, browser.Fields(c.headers, c.order, c.cookieHeader(), c.referer))
		if err != nil {
			return nil, err
		}
		c.storeCookies(resp.Header)
		loc := resp.Header.Get("Location")
		if resp.Status < 300 || resp.Status >= 400 || loc == "" {
			return resp, nil
		}
		u, err := url.Parse(next)
		if err == nil {
			u, err = u.Parse(loc)
		}
		if err != nil || u.Host != c.base.Host || hop == maxRedirects {
			return nil, fmt.Errorf("%s redirects to %s", target, loc)
		}
		next = u.String()
	}
}
