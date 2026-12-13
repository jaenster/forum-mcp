package browser

import (
	"net/http"
	"strings"
	"testing"
)

const firefox = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:162.0) Gecko/20100101 Firefox/162.0"

func names(fields []Field) string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = f.Name
	}
	return strings.Join(out, " ")
}

func TestDetect(t *testing.T) {
	cases := map[string]Family{
		firefox: {Name: "firefox", Major: 162},
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36 Edg/150.0.0.0": {Name: "chrome", Major: 150},
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/27.2 Safari/605.1.15":         {Name: "safari", Major: 27},
		"curl/8.7.1": {},
	}
	for ua, want := range cases {
		if got := Detect(ua); got != want {
			t.Errorf("Detect(%q) = %+v, want %+v", ua, got, want)
		}
	}
}

func TestFieldsGuest(t *testing.T) {
	if got := names(Fields(nil, nil, "sid=1", "https://x/")); got != "User-Agent Accept Cookie" {
		t.Errorf("guest fields = %s", got)
	}
}

// A login captured without an order falls back to the family's own.
func TestFieldsDefaultOrder(t *testing.T) {
	headers := map[string]string{
		"User-Agent": firefox, "Accept": "text/html", "Accept-Language": "en", "Dnt": "1",
		"Sec-Fetch-Dest": "document", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Site": "cross-site",
	}
	fields := Fields(headers, nil, "sid=1", "")
	want := "User-Agent Accept Accept-Language Accept-Encoding Dnt Cookie Sec-Fetch-Dest Sec-Fetch-Mode Sec-Fetch-Site Priority Te"
	if got := names(fields); got != want {
		t.Errorf("fields = %s\nwant     %s", got, want)
	}
	for _, f := range fields {
		if f.Name == "Sec-Fetch-Site" && f.Value != "none" {
			t.Errorf("Sec-Fetch-Site = %q without a referer", f.Value)
		}
	}
}

// The browser's own order is kept, and headers it could not show are slotted in.
func TestFieldsCapturedOrder(t *testing.T) {
	in := http.Header{}
	raw := []string{"Host", "User-Agent", "Accept", "Accept-Language", "Accept-Encoding", "Content-Type", "Content-Length", "Origin", "X-Odd", "Connection", "Referer", "Cookie", "Sec-Fetch-Mode"}
	for _, name := range raw {
		in.Set(name, "v")
	}
	in.Set("User-Agent", firefox)

	headers, order := Capture(in, raw)
	if _, kept := headers["Cookie"]; kept {
		t.Error("the cookie value was captured")
	}
	got := names(Fields(headers, order, "sid=1", "https://board/"))
	want := "User-Agent Accept Accept-Language Accept-Encoding X-Odd Referer Cookie Sec-Fetch-Mode Sec-Fetch-Site Priority Te"
	if got != want {
		t.Errorf("fields = %s\nwant     %s", got, want)
	}
}
