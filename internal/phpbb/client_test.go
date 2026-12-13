package phpbb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/jaenster/forum-mcp/internal/store"
)

func TestBrowserHeaders(t *testing.T) {
	var seen []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Clone())
		w.Write([]byte(`<html><body><div id="page-body"></div></body></html>`))
	}))
	defer srv.Close()

	base, _ := url.Parse(srv.URL + "/forum/")
	site := &store.Site{
		Headers: map[string]string{"User-Agent": "TestBrowser/1.0", "Sec-Fetch-Mode": "navigate"},
		Cookies: []store.Cookie{{Name: "board_sid", Value: "abc"}},
	}
	c := New(base, site, nil)
	ctx := context.Background()
	if _, err := c.Forums(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Topics(ctx, 3, 0); err != nil {
		t.Fatal(err)
	}

	first, second := seen[0], seen[1]
	if first.Get("User-Agent") != "TestBrowser/1.0" || first.Get("Cookie") != "board_sid=abc" {
		t.Errorf("first request headers = %v", first)
	}
	if first.Get("Referer") != "" || first.Get("Sec-Fetch-Site") != "none" {
		t.Errorf("first request claims an origin: %v", first)
	}
	if second.Get("Referer") != srv.URL+"/forum/index.php" || second.Get("Sec-Fetch-Site") != "same-origin" {
		t.Errorf("second request headers = %v", second)
	}
}
