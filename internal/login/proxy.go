// Package login obtains a board session by letting the user log in through
// their own browser, pointed at a loopback proxy in front of the board.
package login

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaenster/forum-mcp/internal/browser"
	"github.com/jaenster/forum-mcp/internal/store"
)

const (
	maxForm     = 1 << 20
	maxRecorded = 1 << 20
)

type Result struct {
	Cookies []store.Cookie
	// Headers and HeaderOrder are the browser's own, from its last page navigation.
	Headers     map[string]string
	HeaderOrder []string
}

type proxy struct {
	remote *url.URL // scheme and host of the board
	local  string   // origin the browser sees

	mu      sync.Mutex
	cookies map[string]string
	headers map[string]string
	order   []string
	done    chan struct{}
	once    sync.Once
}

// Run serves the board on a loopback port until the user has logged in, then
// returns the session cookies and the browser's headers. open is called with
// the URL the user must visit.
func Run(ctx context.Context, base *url.URL, open func(string)) (*Result, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &proxy{
		remote:  &url.URL{Scheme: base.Scheme, Host: base.Host},
		local:   "http://" + ln.Addr().String(),
		cookies: map[string]string{},
		done:    make(chan struct{}),
	}
	rp := &httputil.ReverseProxy{
		Rewrite:        p.rewrite,
		ModifyResponse: p.modify,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "forum-mcp could not reach the board: "+err.Error(), http.StatusBadGateway)
		},
	}
	srv := &http.Server{
		Handler:           rp,
		ReadHeaderTimeout: 10 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, c)
		},
	}
	go srv.Serve(recordingListener{ln})
	defer func() {
		// Let the browser receive the confirmation page before closing.
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()

	open(p.local + base.Path + "ucp.php?mode=login")

	select {
	case <-p.done:
	case <-ctx.Done():
		return nil, errors.New("login was not completed")
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	res := &Result{Headers: p.headers, HeaderOrder: p.order}
	for name, value := range p.cookies {
		res.Cookies = append(res.Cookies, store.Cookie{Name: name, Value: value})
	}
	return res, nil
}

func (p *proxy) rewrite(pr *httputil.ProxyRequest) {
	pr.SetURL(p.remote)
	out := pr.Out
	out.Host = p.remote.Host
	// Let the transport negotiate compression so responses can be rewritten.
	out.Header.Del("Accept-Encoding")
	for _, h := range []string{"Referer", "Origin"} {
		if v := out.Header.Get(h); v != "" {
			out.Header.Set(h, strings.Replace(v, p.local, p.remote.String(), 1))
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	// Browsers do not scope cookies by port, so the request may carry cookies
	// of other things the user runs on loopback. Only the board's own go out.
	sent := pr.In.Cookies()
	out.Header.Del("Cookie")
	for _, ck := range sent {
		if _, ours := p.cookies[ck.Name]; ours {
			out.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
		}
	}

	// The latest page navigation wins: the login POST is the one that shows
	// where the browser puts its cookies and referer.
	if strings.Contains(pr.In.Header.Get("Accept"), "text/html") {
		var raw []string
		if conn, ok := pr.In.Context().Value(connKey{}).(*recordingConn); ok {
			raw = conn.headerOrder(pr.In.Method)
		}
		p.headers, p.order = browser.Capture(pr.In.Header, raw)
	}

	if out.Method == http.MethodPost && strings.HasSuffix(out.URL.Path, "/ucp.php") && out.URL.Query().Get("mode") == "login" {
		keepLoggedIn(out)
	}
}

type connKey struct{}

// recordingListener hands out connections that remember what was read from
// them: net/http keeps header values but not the order they arrived in.
type recordingListener struct{ net.Listener }

func (l recordingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &recordingConn{Conn: c}, nil
}

type recordingConn struct {
	net.Conn
	mu  sync.Mutex
	buf []byte
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.buf = append(c.buf, p[:n]...)
	if len(c.buf) > maxRecorded {
		c.buf = c.buf[len(c.buf)-maxRecorded/2:]
	}
	c.mu.Unlock()
	return n, err
}

// headerOrder returns the header names of the most recent request with the
// given method on this connection, in the order the browser sent them.
func (c *recordingConn) headerOrder(method string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	start := bytes.LastIndex(c.buf, []byte("\r\n"+method+" "))
	if start >= 0 {
		start += 2
	} else if bytes.HasPrefix(c.buf, []byte(method+" ")) {
		start = 0
	} else {
		return nil
	}
	head, _, found := bytes.Cut(c.buf[start:], []byte("\r\n\r\n"))
	if !found {
		return nil
	}
	var names []string
	for _, line := range bytes.Split(head, []byte("\r\n"))[1:] {
		if name, _, ok := bytes.Cut(line, []byte(":")); ok {
			names = append(names, string(name))
		}
	}
	return names
}

// keepLoggedIn ticks "remember me" on the login form: only the autologin key
// outlives the short-lived session id.
func keepLoggedIn(req *http.Request) {
	if !strings.HasPrefix(req.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, maxForm))
	if err != nil {
		return
	}
	body := raw
	if form, err := url.ParseQuery(string(raw)); err == nil {
		form.Set("autologin", "on")
		body = []byte(form.Encode())
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Length", strconv.Itoa(len(body)))
}

func (p *proxy) modify(resp *http.Response) error {
	cookies := resp.Cookies()
	resp.Header.Del("Set-Cookie")
	resp.Header.Del("Content-Security-Policy")
	resp.Header.Del("Strict-Transport-Security")

	p.mu.Lock()
	for _, ck := range cookies {
		if ck.MaxAge < 0 || ck.Value == "" {
			delete(p.cookies, ck.Name)
		} else {
			p.cookies[ck.Name] = ck.Value
		}
		// The browser holds the cookie for the loopback origin instead.
		ck.Domain, ck.Secure, ck.SameSite = "", false, http.SameSiteDefaultMode
		resp.Header.Add("Set-Cookie", ck.String())
	}
	loggedIn := p.loggedIn()
	p.mu.Unlock()

	if loggedIn {
		p.once.Do(func() { close(p.done) })
		return replaceBody(resp, []byte(donePage))
	}

	if loc := resp.Header.Get("Location"); loc != "" {
		resp.Header.Set("Location", p.localize(loc))
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		resp.Body = io.NopCloser(bytes.NewReader([]byte(p.localize(string(body)))))
		resp.ContentLength = -1
		resp.Header.Del("Content-Length")
	}
	return nil
}

// loggedIn reports whether the board has issued a session for a registered
// user; phpBB names the cookies <prefix>_u and <prefix>_sid, with u=1 for guests.
func (p *proxy) loggedIn() bool {
	user, sid := false, false
	for name, value := range p.cookies {
		switch {
		case strings.HasSuffix(name, "_u"):
			user = value != "1"
		case strings.HasSuffix(name, "_sid"):
			sid = true
		}
	}
	return user && sid
}

func (p *proxy) localize(s string) string {
	for _, scheme := range []string{"https://", "http://"} {
		s = strings.ReplaceAll(s, scheme+p.remote.Host, p.local)
	}
	return s
}

func replaceBody(resp *http.Response, body []byte) error {
	resp.Body.Close()
	resp.StatusCode, resp.Status = http.StatusOK, "200 OK"
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Set("Content-Length", fmt.Sprint(len(body)))
	resp.Header.Set("Content-Type", "text/html; charset=utf-8")
	resp.Header.Del("Location")
	resp.Header.Del("Refresh")
	return nil
}

const donePage = `<!doctype html><meta charset="utf-8"><title>forum-mcp</title>
<body style="font:16px system-ui;max-width:32em;margin:15vh auto;text-align:center">
<h1>Logged in</h1><p>forum-mcp has your session. You can close this tab.</p></body>`
