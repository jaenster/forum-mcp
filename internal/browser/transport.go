package browser

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

const (
	timeout = 30 * time.Second
	maxBody = 8 << 20
)

type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Transport performs single GET requests. It neither follows redirects nor
// keeps cookies; the caller owns both.
type Transport interface {
	Get(ctx context.Context, url string, fields []Field) (*Response, error)
	// Describe names the client the board sees, for diagnostics.
	Describe() string
}

type versioned struct {
	major   int
	profile profiles.ClientProfile
	name    string
}

// Profiles per family, oldest first. A browser newer than the newest profile
// gets that one: handshakes change far less often than version numbers.
var (
	firefoxProfiles = []versioned{
		{117, profiles.Firefox_117, "Firefox 117"}, {120, profiles.Firefox_120, "Firefox 120"},
		{123, profiles.Firefox_123, "Firefox 123"}, {132, profiles.Firefox_132, "Firefox 132"},
		{133, profiles.Firefox_133, "Firefox 133"}, {135, profiles.Firefox_135, "Firefox 135"},
		{147, profiles.Firefox_147, "Firefox 147"}, {148, profiles.Firefox_148, "Firefox 148"},
	}
	chromeProfiles = []versioned{
		{117, profiles.Chrome_117, "Chrome 117"}, {120, profiles.Chrome_120, "Chrome 120"},
		{124, profiles.Chrome_124, "Chrome 124"}, {131, profiles.Chrome_131, "Chrome 131"},
		{133, profiles.Chrome_133, "Chrome 133"}, {144, profiles.Chrome_144, "Chrome 144"},
		{146, profiles.Chrome_146, "Chrome 146"}, {150, profiles.Chrome_150, "Chrome 150"},
		{152, profiles.Chrome_152, "Chrome 152"}, {154, profiles.Chrome_154, "Chrome 154"},
	}
	safariProfiles = []versioned{
		{15, profiles.Safari_15_6_1, "Safari 15.6"}, {16, profiles.Safari_16_0, "Safari 16"},
		{27, profiles.Safari_27_2, "Safari 27.2"},
	}
	safariMobileProfiles = []versioned{
		{15, profiles.Safari_IOS_15_6, "Safari iOS 15.6"}, {16, profiles.Safari_IOS_16_0, "Safari iOS 16"},
		{17, profiles.Safari_IOS_17_0, "Safari iOS 17"}, {18, profiles.Safari_IOS_18_5, "Safari iOS 18.5"},
		{26, profiles.Safari_IOS_26_0, "Safari iOS 26"},
	}
)

func pick(list []versioned, major int) versioned {
	best := list[0]
	for _, v := range list {
		if v.major <= major {
			best = v
		}
	}
	return best
}

// NewTransport returns a transport matching the browser behind userAgent, or
// a plain one when there is no browser to match (guests, unknown agents).
func NewTransport(userAgent string) Transport {
	var list []versioned
	switch f := Detect(userAgent); {
	case f.Name == "firefox":
		list = firefoxProfiles
	case f.Name == "chrome":
		list = chromeProfiles
	case f.Name == "safari" && f.Mobile:
		list = safariMobileProfiles
	case f.Name == "safari":
		list = safariProfiles
	default:
		return plain{}
	}
	match := pick(list, Detect(userAgent).Major)
	client, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(),
		tls_client.WithClientProfile(match.profile),
		tls_client.WithTimeoutSeconds(int(timeout.Seconds())),
		tls_client.WithNotFollowRedirects(),
		tls_client.WithDisableHttp3(),
	)
	if err != nil {
		return plain{}
	}
	return &impersonating{client: client, name: match.name}
}

type impersonating struct {
	client tls_client.HttpClient
	name   string
}

func (t *impersonating) Describe() string {
	return "browser headers with " + t.name + " TLS and HTTP/2 fingerprint"
}

func (t *impersonating) Get(ctx context.Context, url string, fields []Field) (*Response, error) {
	req, err := fhttp.NewRequestWithContext(ctx, fhttp.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	order := make([]string, len(fields))
	for i, f := range fields {
		name := strings.ToLower(f.Name)
		req.Header[name] = []string{f.Value}
		order[i] = name
	}
	req.Header[fhttp.HeaderOrderKey] = order

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	return &Response{Status: resp.StatusCode, Header: http.Header(resp.Header), Body: body}, nil
}

// plain is Go's own HTTP client, for requests that do not claim to be a browser.
type plain struct{}

var plainClient = &http.Client{
	Timeout:       timeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (plain) Describe() string { return "plain client" }

func (plain) Get(ctx context.Context, url string, fields []Field) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for _, f := range fields {
		req.Header.Set(f.Name, f.Value)
	}
	resp, err := plainClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}
