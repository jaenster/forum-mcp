// Package browser makes requests the way the user's own browser does: the
// headers it sent during login in the order it sent them, over a connection
// with that browser family's TLS and HTTP/2 fingerprint.
package browser

import (
	"net/http"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const (
	guestUserAgent = "Mozilla/5.0 (compatible; forum-mcp; +https://modelcontextprotocol.io)"
	guestAccept    = "text/html,application/xhtml+xml"
)

// StockHeaders are the navigation headers of a current Firefox, for guests on
// boards that only serve browsers.
func StockHeaders() map[string]string {
	platform := map[string]string{
		"darwin":  "Macintosh; Intel Mac OS X 10.15",
		"windows": "Windows NT 10.0; Win64; x64",
	}[runtime.GOOS]
	if platform == "" {
		platform = "X11; Linux x86_64"
	}
	return map[string]string{
		"User-Agent":                "Mozilla/5.0 (" + platform + "; rv:148.0) Gecko/20100101 Firefox/148.0",
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language":           "en-US,en;q=0.5",
		"Upgrade-Insecure-Requests": "1",
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-User":            "?1",
	}
}

// Field is one request header; a slice of them keeps the order on the wire.
type Field struct {
	Name  string
	Value string
}

// Family identifies a browser engine and its major version.
type Family struct {
	Name  string // "firefox", "chrome", "safari" or "" when unrecognised
	Major int
	// Mobile is set for Safari on iPhone and iPad, which has its own fingerprint.
	Mobile bool
}

var (
	firefoxUA = regexp.MustCompile(`Firefox/(\d+)`)
	chromeUA  = regexp.MustCompile(`(?:Chrome|CriOS)/(\d+)`)
	safariUA  = regexp.MustCompile(`Version/(\d+)[\d.]* .*Safari/`)
)

// Detect reads the browser family out of a User-Agent. Chromium derivatives
// (Edge, Brave, Opera, Vivaldi) count as Chrome: they share its network stack.
func Detect(userAgent string) Family {
	major := func(m []string) int {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if m := firefoxUA.FindStringSubmatch(userAgent); m != nil {
		return Family{Name: "firefox", Major: major(m)}
	}
	if m := chromeUA.FindStringSubmatch(userAgent); m != nil {
		return Family{Name: "chrome", Major: major(m)}
	}
	if m := safariUA.FindStringSubmatch(userAgent); m != nil {
		mobile := strings.Contains(userAgent, "iPhone") || strings.Contains(userAgent, "iPad")
		return Family{Name: "safari", Major: major(m), Mobile: mobile}
	}
	return Family{}
}

// navigationOrder is each family's header order for a page navigation over
// HTTP/2. It places headers the login capture could not, and stands in when
// no order was captured at all.
var navigationOrder = map[string][]string{
	"firefox": {
		"User-Agent", "Accept", "Accept-Language", "Accept-Encoding", "Referer", "Dnt", "Sec-Gpc",
		"Cookie", "Upgrade-Insecure-Requests", "Sec-Fetch-Dest", "Sec-Fetch-Mode", "Sec-Fetch-Site",
		"Sec-Fetch-User", "Priority", "Te",
	},
	"chrome": {
		"Sec-Ch-Ua", "Sec-Ch-Ua-Mobile", "Sec-Ch-Ua-Platform", "Upgrade-Insecure-Requests", "User-Agent",
		"Accept", "Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-User", "Sec-Fetch-Dest", "Referer",
		"Accept-Encoding", "Accept-Language", "Cookie", "Priority",
	},
	"safari": {
		"Sec-Fetch-Dest", "User-Agent", "Accept", "Referer", "Sec-Fetch-Site", "Sec-Fetch-Mode",
		"Accept-Language", "Priority", "Accept-Encoding", "Cookie",
	},
}

// secureOnly are headers a browser sends to an HTTPS board but not to the
// plain-HTTP loopback proxy it logged in through, so they are never captured.
var secureOnly = map[string]map[string]string{
	"firefox": {"Accept-Encoding": "gzip, deflate, br, zstd", "Priority": "u=0, i", "Te": "trailers"},
	"chrome":  {"Accept-Encoding": "gzip, deflate, br, zstd", "Priority": "u=0, i"},
	"safari":  {"Accept-Encoding": "gzip, deflate, br", "Priority": "u=0, i"},
}

// perRequest are captured for their position only; their value depends on
// the request being made.
var perRequest = []string{"Cookie", "Referer", "Sec-Fetch-Site"}

// Fields builds the headers for navigating to a board page. headers and
// order are what the browser sent during login; both are empty for a guest,
// who gets a plain, honest client. cookie and referer may be empty.
func Fields(headers map[string]string, order []string, cookie, referer string) []Field {
	ua := headers["User-Agent"]
	if ua == "" {
		fields := []Field{{"User-Agent", guestUserAgent}, {"Accept", guestAccept}}
		if cookie != "" {
			fields = append(fields, Field{"Cookie", cookie})
		}
		return fields
	}

	family := Detect(ua).Name
	values := map[string]string{}
	for name, value := range headers {
		values[http.CanonicalHeaderKey(name)] = value
	}
	for name, value := range secureOnly[family] {
		values[name] = value
	}
	values["Cookie"], values["Referer"] = cookie, referer
	delete(values, "Sec-Fetch-Site")
	if values["Sec-Fetch-Mode"] != "" {
		values["Sec-Fetch-Site"] = "none"
		if referer != "" {
			values["Sec-Fetch-Site"] = "same-origin"
		}
	}

	var fields []Field
	for _, name := range complete(order, navigationOrder[family], values) {
		if value := values[name]; value != "" {
			fields = append(fields, Field{name, value})
		}
	}
	return fields
}

// complete returns the captured order extended with every header that has a
// value but no position yet, each placed where the reference order has it.
func complete(captured, reference []string, values map[string]string) []string {
	order := make([]string, 0, len(captured)+len(values))
	placed := map[string]bool{}
	for _, name := range captured {
		name = http.CanonicalHeaderKey(name)
		if !placed[name] {
			placed[name] = true
			order = append(order, name)
		}
	}

	insert := func(name string, before []string) {
		placed[name] = true
		for _, next := range before {
			for i, have := range order {
				if have == next {
					order = append(order[:i], append([]string{name}, order[i:]...)...)
					return
				}
			}
		}
		order = append(order, name)
	}
	for i, name := range reference {
		if !placed[name] && values[name] != "" {
			insert(name, reference[i+1:])
		}
	}
	// Headers the reference does not know keep a stable place at the end.
	for _, name := range sortedKeys(values) {
		if !placed[name] && values[name] != "" {
			insert(name, nil)
		}
	}
	return order
}

// Capture reduces the headers of a navigation request seen by the login
// proxy to what is worth replaying: the values that describe the browser,
// and the order of everything a later navigation will carry.
func Capture(header http.Header, rawOrder []string) (map[string]string, []string) {
	skip := map[string]bool{
		"Host": true, "Connection": true, "Content-Length": true, "Content-Type": true, "Origin": true,
		"Cache-Control": true, "Pragma": true, "Accept-Encoding": true,
	}
	positional := map[string]bool{}
	for _, name := range perRequest {
		positional[name] = true
	}

	values := map[string]string{}
	for name := range header {
		if !skip[name] && !positional[name] && !strings.HasPrefix(name, "If-") {
			values[name] = header.Get(name)
		}
	}
	var order []string
	for _, name := range rawOrder {
		name = http.CanonicalHeaderKey(name)
		// Accept-Encoding differs between the proxy and the board, but sits in the same place.
		if _, ok := values[name]; ok || positional[name] || name == "Accept-Encoding" {
			order = append(order, name)
		}
	}
	return values, order
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
