// Package phpbb reads phpBB 3.x boards that use a prosilver-derived style.
package phpbb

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
	"github.com/jaenster/forum-mcp/internal/forum"
	"github.com/jaenster/forum-mcp/internal/store"
)

const (
	minInterval  = time.Second
	cacheTTL     = time.Minute
	cacheSize    = 64
	maxRedirects = 5
)

// SessionStore lets a client share its login with other processes: Load
// returns the latest saved cookies, Save persists rotated ones.
type SessionStore interface {
	Load() []store.Cookie
	Save([]store.Cookie)
}

type Client struct {
	base      *url.URL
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

var _ forum.Board = (*Client)(nil)

// New returns a client for the board at base. A site without cookies is
// browsed as a guest; session may be nil when nothing needs persisting.
func New(base *url.URL, site *store.Site, session SessionStore) *Client {
	c := &Client{base: base, session: session, cache: map[string]cached{}}
	if site == nil {
		site = &store.Site{}
	}
	c.headers, c.order = site.Headers, site.HeaderOrder
	c.transport = browser.NewTransport(site.Headers["User-Agent"])
	c.setCookies(site.Cookies)
	return c
}

// Transport describes the kind of client the board sees.
func (c *Client) Transport() string {
	return c.transport.Describe()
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

// hasLogin reports whether the cookies claim a registered user; phpBB gives
// guests the user id 1.
func hasLogin(cookies []store.Cookie) bool {
	for _, ck := range cookies {
		if strings.HasSuffix(ck.Name, "_u") && ck.Value != "" && ck.Value != "1" {
			return true
		}
	}
	return false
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

// Expired reports whether a saved login was rejected by the board, leaving
// the client browsing as a guest.
func (c *Client) Expired() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.expired
}

func (c *Client) url(page string, q url.Values) string {
	u := *c.base
	u.Path += page
	u.RawQuery = q.Encode()
	return u.String()
}

// get fetches and parses a board page, serialising and spacing out requests
// so an eager caller cannot hammer the board.
func (c *Client) get(ctx context.Context, page string, q url.Values) (*goquery.Document, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	target := c.url(page, q)
	if hit, ok := c.cache[target]; ok && time.Since(hit.at) < cacheTTL {
		return goquery.NewDocumentFromReader(bytes.NewReader(hit.body))
	}

	body, doc, err := c.fetch(ctx, target)
	if err != nil {
		return nil, err
	}

	// Another process may have rotated the autologin key since we loaded it;
	// pick up its cookies before concluding the login is gone.
	if hasLogin(c.saved) && !loggedIn(doc) {
		recovered := false
		if c.session != nil {
			if fresh := c.session.Load(); hasLogin(fresh) && !sameCookies(fresh, c.saved) {
				c.setCookies(fresh)
				if body, doc, err = c.fetch(ctx, target); err != nil {
					return nil, err
				}
				recovered = loggedIn(doc)
			}
		}
		c.expired = !recovered
	}

	if now := c.cookies(); !sameCookies(now, c.saved) {
		// A guest session replacing a rejected login is not worth keeping;
		// the stale login stays on disk until the user logs in again.
		if !c.expired {
			c.saved = now
			if c.session != nil && hasLogin(now) {
				c.session.Save(now)
			}
		}
	}

	if err := pageError(doc); err != nil {
		return nil, err
	}

	if len(c.cache) >= cacheSize {
		clear(c.cache)
	}
	c.cache[target] = cached{body: body, at: time.Now()}
	return doc, nil
}

func (c *Client) fetch(ctx context.Context, target string) ([]byte, *goquery.Document, error) {
	if wait := minInterval - time.Since(c.last); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	defer func() { c.last = time.Now() }()
	defer func() { c.referer = target }()

	var resp *browser.Response
	for hop, next := 0, target; ; hop++ {
		var err error
		resp, err = c.transport.Get(ctx, next, browser.Fields(c.headers, c.order, c.cookieHeader(), c.referer))
		if err != nil {
			return nil, nil, err
		}
		c.storeCookies(resp.Header)
		loc := resp.Header.Get("Location")
		if resp.Status < 300 || resp.Status >= 400 || loc == "" {
			break
		}
		u, err := url.Parse(next)
		if err == nil {
			u, err = u.Parse(loc)
		}
		if err != nil || u.Host != c.base.Host || hop == maxRedirects {
			return nil, nil, fmt.Errorf("%s redirects to %s", target, loc)
		}
		next = u.String()
	}

	if resp.Header.Get("Cf-Mitigated") == "challenge" {
		return nil, nil, fmt.Errorf("%s is behind a Cloudflare challenge that only a browser can pass", c.base.Host)
	}
	body := resp.Body
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	// phpBB reports its own errors (no such topic, not permitted) as styled
	// pages with a 4xx status; those are handled by pageError.
	if resp.Status >= 400 && doc.Find("#message, form#login, #page-body").Length() == 0 {
		return nil, nil, fmt.Errorf("%s: HTTP %d", target, resp.Status)
	}
	if doc.Find("#page-body, #wrap, #phpbb").Length() == 0 {
		return nil, nil, fmt.Errorf("%s does not look like a phpBB 3 board with a prosilver-based style", c.base)
	}
	return body, doc, nil
}

func loggedIn(doc *goquery.Document) bool {
	return doc.Find(`a[href*="mode=logout"]`).Length() > 0
}

// pageError turns phpBB's message and login pages into errors.
func pageError(doc *goquery.Document) error {
	if msg := doc.Find("#message p").First(); msg.Length() > 0 {
		text := strings.Join(strings.Fields(msg.Text()), " ")
		lower := strings.ToLower(text)
		if !loggedIn(doc) && (strings.Contains(lower, "not permitted") || strings.Contains(lower, "not authorised") ||
			strings.Contains(lower, "not authorized") || strings.Contains(lower, "need to login") || strings.Contains(lower, "registered and logged in")) {
			return fmt.Errorf("%w: %s", forum.ErrLoginRequired, text)
		}
		return fmt.Errorf("board says: %s", text)
	}
	if doc.Find("form#login").Length() > 0 && doc.Find(".post, .topiclist, .search").Length() == 0 {
		text := strings.Join(strings.Fields(doc.Find("form#login .error, form#login p").First().Text()), " ")
		return fmt.Errorf("%w: %s", forum.ErrLoginRequired, text)
	}
	return nil
}
