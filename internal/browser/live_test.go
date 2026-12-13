package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestLiveFingerprint shows what a fingerprinting server sees. It needs the
// network, so it only runs with FORUM_MCP_LIVE=1.
func TestLiveFingerprint(t *testing.T) {
	if os.Getenv("FORUM_MCP_LIVE") == "" {
		t.Skip("set FORUM_MCP_LIVE=1 to run")
	}
	agents := map[string]string{
		"firefox": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:162.0) Gecko/20100101 Firefox/162.0",
		"chrome":  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36",
		"guest":   "",
	}
	for name, ua := range agents {
		headers := map[string]string{}
		if ua != "" {
			headers = map[string]string{
				"User-Agent": ua, "Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
				"Accept-Language": "en-US,en;q=0.9", "Upgrade-Insecure-Requests": "1",
				"Sec-Fetch-Dest": "document", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-User": "?1",
			}
		}
		tr := NewTransport(ua)
		resp, err := tr.Get(context.Background(), "https://tls.peet.ws/api/all", Fields(headers, nil, "a=b", "https://tls.peet.ws/"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var out struct {
			HTTPVersion string `json:"http_version"`
			TLS         struct {
				JA4 string `json:"ja4"`
			} `json:"tls"`
			HTTP2 struct {
				Akamai string `json:"akamai_fingerprint"`
				Frames []struct {
					Headers []string `json:"headers"`
				} `json:"sent_frames"`
			} `json:"http2"`
		}
		if err := json.Unmarshal(resp.Body, &out); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, resp.Body)
		}
		var sent []string
		for _, f := range out.HTTP2.Frames {
			for _, h := range f.Headers {
				sent = append(sent, strings.SplitN(strings.TrimPrefix(h, ":"), ":", 2)[0])
			}
		}
		t.Logf("%s (%s)\n  http %s\n  ja4 %s\n  h2  %s\n  headers %s", name, tr.Describe(), out.HTTPVersion, out.TLS.JA4, out.HTTP2.Akamai, strings.Join(sent, " "))
	}
}
