// Package phpbb reads phpBB 3.x boards that use a prosilver-derived style.
package phpbb

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/jaenster/forum-mcp/internal/forum"
	"github.com/jaenster/forum-mcp/internal/store"
	"github.com/jaenster/forum-mcp/internal/web"
)

type Client struct {
	*web.Client
}

var _ forum.Board = (*Client)(nil)

// New returns a client for the board at base. A site without cookies is
// browsed as a guest; session may be nil when nothing needs persisting.
func New(base *url.URL, site *store.Site, session web.SessionStore) *Client {
	return &Client{web.New(base, site, session, web.Dialect{
		HasLogin: hasLogin,
		LoggedIn: loggedIn,
		Check:    check,
	})}
}

func (c *Client) get(ctx context.Context, page string, q url.Values) (*goquery.Document, error) {
	u := *c.Base()
	u.Path += page
	u.RawQuery = q.Encode()
	return c.Get(ctx, u.String())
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

func loggedIn(doc *goquery.Document) bool {
	return doc.Find(`a[href*="mode=logout"]`).Length() > 0
}

// check turns phpBB's message and login pages into errors, and rejects pages
// that are not phpBB's at all.
func check(status int, doc *goquery.Document) error {
	// phpBB reports its own errors (no such topic, not permitted) as styled
	// pages with a 4xx status.
	if status >= 400 && doc.Find("#message, form#login, #page-body").Length() == 0 {
		return fmt.Errorf("the board answered HTTP %d", status)
	}
	if doc.Find("#page-body, #wrap, #phpbb").Length() == 0 {
		return fmt.Errorf("this does not look like a phpBB 3 board with a prosilver-based style")
	}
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
