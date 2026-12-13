package login

import (
	"net/url"
	"strings"
	"testing"
)

func TestFromCurl(t *testing.T) {
	const pasted = `curl 'https://board.example/forum.php?f=3' --compressed \
  -H 'User-Agent: Mozilla/5.0 (X11; Linux x86_64; rv:148.0) Gecko/20100101 Firefox/148.0' \
  -H 'Accept: text/html,*/*;q=0.8' -H 'Accept-Encoding: gzip, deflate, br, zstd' \
  -H "Referer: https://board.example/" -H 'Connection: keep-alive' \
  -H 'Cookie: sess=abc=def; cf_clearance=xyz' -H 'Sec-Fetch-Mode: navigate'`
	base, _ := url.Parse("https://board.example/")
	res, err := FromCurl(pasted, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Cookies) != 2 || res.Cookies[0].Name != "sess" || res.Cookies[0].Value != "abc=def" || res.Cookies[1].Value != "xyz" {
		t.Errorf("cookies = %+v", res.Cookies)
	}
	if res.Headers["Accept"] != "text/html,*/*;q=0.8" || res.Headers["Cookie"] != "" || res.Headers["Referer"] != "" {
		t.Errorf("headers = %v", res.Headers)
	}
	if got := strings.Join(res.HeaderOrder, " "); got != "User-Agent Accept Accept-Encoding Referer Cookie Sec-Fetch-Mode" {
		t.Errorf("order = %s", got)
	}

	other, _ := url.Parse("https://elsewhere.example/")
	if _, err := FromCurl(pasted, other); err == nil {
		t.Error("accepted a request for another host")
	}
}
