package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/jaenster/forum-mcp/internal/store"
)

type memorySession struct {
	cookies []store.Cookie
	saves   int
}

func (m *memorySession) Load() []store.Cookie { return m.cookies }

func (m *memorySession) Save(cookies []store.Cookie) {
	m.cookies = cookies
	m.saves++
}

// board serves one page that hands out the given cookie.
func board(t *testing.T, cookie string) *url.URL {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", cookie+"; Path=/")
		w.Write([]byte("<html><body>board</body></html>"))
	}))
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func dialect(hasLogin bool) Dialect {
	return Dialect{
		HasLogin: func(cookies []store.Cookie) bool { return hasLogin && len(cookies) > 0 },
		LoggedIn: func(*goquery.Document) bool { return false },
		Check:    func(int, *goquery.Document) error { return nil },
	}
}

func TestGuestCookiesArePersisted(t *testing.T) {
	base := board(t, "visitor=abc")
	session := &memorySession{}
	site := &store.Site{Headers: map[string]string{"User-Agent": "TestBrowser/1.0"}}
	c := New(base, site, session, dialect(false))

	if _, err := c.Get(context.Background(), base.String()); err != nil {
		t.Fatal(err)
	}
	want := []store.Cookie{{Name: "visitor", Value: "abc"}}
	if session.saves != 1 || !sameCookies(session.cookies, want) {
		t.Fatalf("saved %d times: %v, want once: %v", session.saves, session.cookies, want)
	}
}

func TestRawPersistsCookies(t *testing.T) {
	base := board(t, "visitor=abc")
	session := &memorySession{}
	site := &store.Site{Headers: map[string]string{"User-Agent": "TestBrowser/1.0"}}
	c := New(base, site, session, Dialect{})

	if _, _, err := c.Raw(context.Background(), base.String()); err != nil {
		t.Fatal(err)
	}
	want := []store.Cookie{{Name: "visitor", Value: "abc"}}
	if session.saves != 1 || !sameCookies(session.cookies, want) {
		t.Fatalf("saved %d times: %v, want once: %v", session.saves, session.cookies, want)
	}
}

func TestRejectedLoginIsNotOverwritten(t *testing.T) {
	base := board(t, "guest=xyz")
	login := []store.Cookie{{Name: "sid", Value: "old"}}
	session := &memorySession{cookies: login}
	site := &store.Site{Headers: map[string]string{"User-Agent": "TestBrowser/1.0"}, Cookies: login}
	c := New(base, site, session, dialect(true))

	if _, err := c.Get(context.Background(), base.String()); err != nil {
		t.Fatal(err)
	}
	if !c.Expired() {
		t.Fatal("rejected login not reported as expired")
	}
	if session.saves != 0 || !sameCookies(session.cookies, login) {
		t.Fatalf("saved login overwritten with %v", session.cookies)
	}
}
